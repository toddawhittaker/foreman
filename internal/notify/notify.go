// Package notify sends Foreman's events to webhooks (SPEC 8.10 to 8.12) and
// keeps their settings, with each address sealed (SPEC 14.8). It is a leaf
// package: it does not import the game controller, which is handed a
// Notifier and calls Emit.
package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/secret"
	"github.com/toddawhittaker/foreman/internal/store"
)

// QueueSize is how many events wait to be sent. When it is full, a new
// event is dropped and logged, never waited for (SPEC 8.12).
const QueueSize = 100

// Errors from the settings methods.
var (
	ErrNoSecretKey = errors.New("FOREMAN_SECRET_KEY is not set, so webhooks cannot be stored")
	ErrNoWebhook   = store.ErrNoWebhook
	// ErrWebhookChanged refuses an edit made from an older reading of the
	// webhook (SPEC 8.10).
	ErrWebhookChanged = store.ErrWebhookChanged
	ErrNoEvents       = errors.New("a webhook needs at least one event")
	ErrBadPreset      = errors.New("unknown webhook preset")
	ErrBadLanguage    = errors.New("unknown language")
)

// Rows is the part of the app database this package uses.
type Rows interface {
	AddWebhook(ctx context.Context, w store.Webhook, seal store.SealFunc, now time.Time) (int64, error)
	UpdateWebhook(ctx context.Context, w store.Webhook, sealedURL []byte, now time.Time) error
	Webhook(ctx context.Context, id int64) (store.Webhook, error)
	ListWebhooks(ctx context.Context) ([]store.Webhook, error)
	DeleteWebhook(ctx context.Context, id int64) error
}

// Notifier keeps the webhooks and delivers events to them.
type Notifier struct {
	rows  Rows
	box   *secret.Box
	log   *slog.Logger
	now   func() time.Time
	queue chan Message
	// full is set once a dropped event is logged, and cleared when the
	// queue drains, so a burst logs one line.
	full atomic.Bool
	// transport makes each attempt; with no client around it, no redirect
	// is followed (SPEC 14.10). Each attempt has its own timeout, and
	// backoff holds the wait before each retry.
	transport http.RoundTripper
	guard     *guard
	timeout   time.Duration
	backoff   []time.Duration
}

// New builds a Notifier. key is FOREMAN_SECRET_KEY, empty when unset: then
// no webhook can be stored or read. Call Run to start delivering.
func New(rows Rows, key secret.Secret, log *slog.Logger) (*Notifier, error) {
	g := newGuard()
	n := &Notifier{
		rows:      rows,
		log:       log,
		now:       time.Now,
		queue:     make(chan Message, QueueSize),
		guard:     g,
		transport: g.transport(),
		timeout:   5 * time.Second,
		backoff:   []time.Duration{time.Second, 5 * time.Second},
	}
	if key.Reveal() != "" {
		box, err := secret.NewBox(key)
		if err != nil {
			return nil, err
		}
		n.box = box
	}
	return n, nil
}

// RefuseDocker makes webhooks refuse the Docker host or socket proxy that
// dockerHost, the DOCKER_HOST value, names (SPEC 14.10). It looks the name
// up once, waiting up to two seconds. Call it before Run.
func (n *Notifier) RefuseDocker(dockerHost string) { n.guard.setDocker(dockerHost) }

// UseResolver replaces the name lookup webhooks use, when saved and when
// connecting; tests use it to stay offline. Call it before RefuseDocker
// and Run.
func (n *Notifier) UseResolver(r Resolver) { n.guard.lookup = r }

// CheckTarget refuses an address that names a host webhooks may not reach,
// including the Docker connection RefuseDocker named, or whose name stands
// for one now. A lookup that fails refuses nothing: the connection is
// checked again when made. The error never holds the address.
func (n *Notifier) CheckTarget(ctx context.Context, raw string) error {
	return n.guard.checkURL(ctx, strings.TrimSpace(raw))
}

// CheckWritten is CheckTarget without the lookup, for a form about to call
// Add or Update, which look the name up themselves.
func (n *Notifier) CheckWritten(raw string) error {
	return n.guard.checkWritten(strings.TrimSpace(raw))
}

// CanStore reports whether webhooks can be kept: a secret key is set.
func (n *Notifier) CanStore() bool { return n != nil && n.box != nil }

// Webhook is a webhook as a page may show it: never its address.
type Webhook struct {
	ID     int64
	Preset Preset
	Host   string
	Lang   i18n.Locale
	// Unreadable is set when the stored address cannot be opened, as after
	// FOREMAN_SECRET_KEY changes: nothing is sent until it is typed again.
	Unreadable bool
	// Plain is set when the address is http://, so messages go unencrypted.
	Plain bool
	// Stamp is a digest of the stored row, its sealed address included, so
	// it changes with any edit. It never holds the address.
	Stamp string
	// Revision grows by one with each edit; Update names the one it read.
	Revision int64
	off      map[Event]bool
}

// On reports whether the webhook is sent e.
func (w Webhook) On(e Event) bool { return !w.off[e] }

// OnEvents lists the events the webhook is sent, in page order.
func (w Webhook) OnEvents() []Event {
	var out []Event
	for _, e := range Events {
		if w.On(e) {
			out = append(out, e)
		}
	}
	return out
}

// AllOn reports whether every event is on.
func (w Webhook) AllOn() bool { return len(w.OnEvents()) == len(Events) }

func fromRow(r store.Webhook) Webhook {
	loc, _ := i18n.Parse(r.Lang)
	return Webhook{ID: r.ID, Preset: Preset(r.Preset), Host: r.Host, Lang: loc, Revision: r.Revision, off: parseEventsOff(r.EventsOff)}
}

// open reads a row's sealed address. ok is false when it cannot be opened.
func (n *Notifier) open(r store.Webhook) (raw string, ok bool) {
	if n.box == nil {
		return "", false
	}
	plain, err := n.box.Open(rowName(r.ID), r.URL)
	if err != nil {
		return "", false
	}
	return string(plain), true
}

// view is the row as a page may see it, with the address's state.
func (n *Notifier) view(r store.Webhook) Webhook {
	w := fromRow(r)
	raw, ok := n.open(r)
	w.Unreadable = !ok
	w.Plain = ok && isPlain(raw)
	w.Stamp = stamp(r)
	return w
}

// stamp digests a stored row. It hashes the sealed address, never the
// opened one, so not even a guessable token can be tested against it.
func stamp(r store.Webhook) string {
	h := sha256.New()
	for _, part := range []string{strconv.FormatInt(r.ID, 10), strconv.FormatInt(r.Revision, 10), r.Preset, r.Host, r.EventsOff, r.Lang, r.UpdatedAt.UTC().Format(time.RFC3339Nano)} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	h.Write(r.URL)
	return hex.EncodeToString(h.Sum(nil))
}

// isPlain reports whether an address sends without encryption.
func isPlain(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(u.Scheme, "http")
}

// Setup is what an admin enters for a webhook. On an edit, an empty URL
// keeps the stored address. Pushover takes AppToken and UserKey in place of
// URL; on an edit each one left empty keeps its stored value.
type Setup struct {
	Preset   Preset
	URL      secret.Secret
	AppToken secret.Secret
	UserKey  secret.Secret
	Events   map[Event]bool
	Lang     i18n.Locale
}

func (n *Notifier) check(s Setup) error {
	switch {
	case !n.CanStore():
		return ErrNoSecretKey
	case !s.Preset.Known():
		return ErrBadPreset
	}
	if _, ok := i18n.Parse(string(s.Lang)); !ok {
		return ErrBadLanguage
	}
	for _, e := range Events {
		if s.Events[e] {
			return nil
		}
	}
	return ErrNoEvents
}

// rowName is the sealed address's authenticated data, so a sealed value
// cannot be moved to another row.
func rowName(id int64) string { return "webhook-" + strconv.FormatInt(id, 10) }

// List returns every webhook. Without a key there are none to show, since
// no address can be read.
func (n *Notifier) List(ctx context.Context) ([]Webhook, error) {
	if !n.CanStore() {
		return nil, nil
	}
	rows, err := n.rows.ListWebhooks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Webhook, len(rows))
	for i, r := range rows {
		out[i] = n.view(r)
	}
	return out, nil
}

// Get returns one webhook, or ErrNoWebhook.
func (n *Notifier) Get(ctx context.Context, id int64) (Webhook, error) {
	if !n.CanStore() {
		return Webhook{}, ErrNoSecretKey
	}
	r, err := n.rows.Webhook(ctx, id)
	if err != nil {
		return Webhook{}, err
	}
	return n.view(r), nil
}

// Add stores a new webhook with its address sealed. The error is one of
// this package's, a CheckURL error, or the database failing; none holds
// the address.
func (n *Notifier) Add(ctx context.Context, s Setup, by string) (Webhook, error) {
	if err := n.check(s); err != nil {
		return Webhook{}, err
	}
	raw, host, err := n.address(ctx, s, "")
	if err != nil {
		return Webhook{}, err
	}
	row := store.Webhook{Preset: string(s.Preset), Host: host, EventsOff: eventsOff(s.Events), Lang: string(s.Lang), CreatedBy: by}
	id, err := n.rows.AddWebhook(ctx, row, func(id int64) ([]byte, error) {
		return n.box.Seal(rowName(id), []byte(raw))
	}, n.now())
	if err != nil {
		return Webhook{}, err
	}
	row.ID = id
	w := fromRow(row)
	w.Plain = isPlain(raw)
	return w, nil
}

// Update changes a webhook that is still at revision, the one its editor
// read; one edited since is ErrWebhookChanged and is not changed (SPEC
// 8.10). With an empty URL the address, preset and host stay as they were.
// For a Pushover webhook that stays Pushover, an empty application token or
// user key keeps that key's stored value.
func (n *Notifier) Update(ctx context.Context, id, revision int64, s Setup, by string) (Webhook, error) {
	if err := n.check(s); err != nil {
		return Webhook{}, err
	}
	old, err := n.rows.Webhook(ctx, id)
	if err != nil {
		return Webhook{}, err
	}
	if old.Revision != revision {
		return Webhook{}, ErrWebhookChanged
	}
	row := store.Webhook{ID: id, Revision: revision, Preset: old.Preset, Host: old.Host, EventsOff: eventsOff(s.Events), Lang: string(s.Lang), UpdatedBy: by}
	kept := n.view(old)
	stored := ""
	if Preset(old.Preset) == s.Preset {
		stored, _ = n.open(old)
	}
	raw, host := "", ""
	if s.ChangesAddress() {
		if raw, host, err = n.address(ctx, s, stored); err != nil {
			return Webhook{}, err
		}
	} else if kept.Unreadable {
		// An address that cannot be read cannot be kept: it must be typed again.
		return Webhook{}, ErrURLMissing
	}
	var sealed []byte
	if raw != "" {
		if sealed, err = n.box.Seal(rowName(id), []byte(raw)); err != nil {
			return Webhook{}, fmt.Errorf("seal the webhook address: %w", err)
		}
		row.Preset, row.Host = string(s.Preset), host
	}
	if err := n.rows.UpdateWebhook(ctx, row, sealed, n.now()); err != nil {
		return Webhook{}, err
	}
	w := fromRow(row)
	w.Revision = revision + 1
	w.Plain = kept.Plain
	if raw != "" {
		w.Plain = isPlain(raw)
	}
	return w, nil
}

// ChangesAddress reports whether s gives a new address or a new key, so
// saving it changes where events go. A change of preset is one only with
// its address or keys; without them Update keeps the stored preset.
func (s Setup) ChangesAddress() bool {
	if s.Preset == Pushover {
		return s.AppToken.Reveal() != "" || s.UserKey.Reveal() != ""
	}
	return s.URL.Reveal() != ""
}

// address is the address s gives and its host. For Pushover it is made
// from the two keys; a key left empty comes from stored, the opened
// address of the same webhook when it already is Pushover. The error never
// holds the address or a key.
func (n *Notifier) address(ctx context.Context, s Setup, stored string) (raw, host string, err error) {
	if s.Preset != Pushover {
		raw = strings.TrimSpace(s.URL.Reveal())
		if host, err = CheckURL(s.Preset, raw); err != nil {
			return "", "", err
		}
		if err := n.guard.checkURL(ctx, raw); err != nil {
			return "", "", err
		}
		return raw, host, nil
	}
	_, token, user := pushoverKeys(stored)
	if t := s.AppToken.Reveal(); t != "" {
		token = t
	}
	if u := s.UserKey.Reveal(); u != "" {
		user = u
	}
	if err := CheckKey(token); err != nil {
		return "", "", err
	}
	if err := CheckKey(user); err != nil {
		return "", "", err
	}
	if err := n.guard.checkURL(ctx, PushoverEndpoint); err != nil {
		return "", "", err
	}
	return pushoverAddress(token, user), PushoverHost, nil
}

// Delete removes a webhook.
func (n *Notifier) Delete(ctx context.Context, id int64) error {
	if !n.CanStore() {
		return ErrNoSecretKey
	}
	return n.rows.DeleteWebhook(ctx, id)
}

// Emit queues m to be sent and returns at once. It never blocks: when the
// queue is full, m is dropped and logged (SPEC 8.12). A nil Notifier drops
// everything, so a caller need not check.
func (n *Notifier) Emit(m Message) {
	if n == nil {
		return
	}
	if m.Time.IsZero() {
		m.Time = n.now()
	}
	select {
	case n.queue <- m:
	default:
		if n.full.CompareAndSwap(false, true) {
			n.log.Warn("notifications dropped: too many are waiting to be sent; more are dropped without a log line until the queue drains",
				"event", string(m.Event), "world", m.World.ID)
		}
	}
}

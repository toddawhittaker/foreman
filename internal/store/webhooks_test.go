package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWebhookLifecycle(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.Webhook(ctx, 1); !errors.Is(err, ErrNoWebhook) {
		t.Fatalf("missing: err = %v, want ErrNoWebhook", err)
	}
	var sealedFor int64
	id, err := s.AddWebhook(ctx, Webhook{Preset: "discord", Host: "discord.com", EventsOff: "stop", Lang: "de", CreatedBy: "todd"},
		func(id int64) ([]byte, error) { sealedFor = id; return []byte{7, 7}, nil }, t0)
	if err != nil {
		t.Fatal(err)
	}
	if sealedFor != id {
		t.Errorf("sealed for row %d, inserted %d", sealedFor, id)
	}
	w, err := s.Webhook(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if w.Preset != "discord" || w.Host != "discord.com" || string(w.URL) != "\x07\x07" || w.EventsOff != "stop" || w.Lang != "de" ||
		w.CreatedBy != "todd" || w.UpdatedBy != "todd" || !w.CreatedAt.Equal(t0) {
		t.Errorf("read back %+v", w)
	}

	// Without a new address, only the events and language change.
	later := t0.Add(time.Hour)
	if err := s.UpdateWebhook(ctx, Webhook{ID: id, Revision: w.Revision, Preset: "ntfy", Host: "ntfy.sh", EventsOff: "", Lang: "fr", UpdatedBy: "ann"}, nil, later); err != nil {
		t.Fatal(err)
	}
	w, _ = s.Webhook(ctx, id)
	if w.Preset != "discord" || w.Host != "discord.com" || string(w.URL) != "\x07\x07" || w.EventsOff != "" || w.Lang != "fr" || w.UpdatedBy != "ann" || !w.UpdatedAt.Equal(later) {
		t.Errorf("after edit without address: %+v", w)
	}
	if err := s.UpdateWebhook(ctx, Webhook{ID: id, Revision: w.Revision, Preset: "ntfy", Host: "ntfy.sh", Lang: "fr", UpdatedBy: "ann"}, []byte{9}, later); err != nil {
		t.Fatal(err)
	}
	w, _ = s.Webhook(ctx, id)
	if w.Preset != "ntfy" || w.Host != "ntfy.sh" || string(w.URL) != "\x09" {
		t.Errorf("after edit with address: %+v", w)
	}

	id2, err := s.AddWebhook(ctx, Webhook{Preset: "generic", Host: "example.com", Lang: "en", CreatedBy: "todd"},
		func(int64) ([]byte, error) { return []byte{1}, nil }, t0)
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.ListWebhooks(ctx)
	if err != nil || len(all) != 2 || all[0].ID != id || all[1].ID != id2 {
		t.Fatalf("list = %+v, %v", all, err)
	}
	if err := s.DeleteWebhook(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWebhook(ctx, id); !errors.Is(err, ErrNoWebhook) {
		t.Errorf("second delete: %v", err)
	}
	if err := s.UpdateWebhook(ctx, Webhook{ID: id, Lang: "en"}, nil, later); !errors.Is(err, ErrNoWebhook) {
		t.Errorf("update of a deleted row: %v", err)
	}
}

// SPEC 8.10: two edits made from the same reading of a webhook do not
// overwrite each other. The first one saves; the second is refused, and the
// row keeps the first one's address.
func TestUpdateWebhookRefusesAStaleRevision(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	id, err := s.AddWebhook(ctx, Webhook{Preset: "generic", Host: "a.example", Lang: "en", CreatedBy: "todd"},
		func(int64) ([]byte, error) { return []byte{1}, nil }, t0)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := s.Webhook(ctx, id)
	first, second := read, read
	first.Host, first.UpdatedBy = "b.example", "ann"
	second.Host, second.UpdatedBy = "c.example", "bob"
	if err := s.UpdateWebhook(ctx, first, []byte{2}, t0); err != nil {
		t.Fatalf("first edit: %v", err)
	}
	if err := s.UpdateWebhook(ctx, second, []byte{3}, t0); !errors.Is(err, ErrWebhookChanged) {
		t.Errorf("second edit from the same reading: err = %v, want ErrWebhookChanged", err)
	}
	if err := s.UpdateWebhook(ctx, Webhook{ID: id, Revision: read.Revision, Lang: "de", UpdatedBy: "bob"}, nil, t0); !errors.Is(err, ErrWebhookChanged) {
		t.Errorf("a stale edit without an address: err = %v, want ErrWebhookChanged", err)
	}
	w, _ := s.Webhook(ctx, id)
	if w.Host != "b.example" || string(w.URL) != "\x02" || w.Lang != "en" || w.UpdatedBy != "ann" || w.Revision != read.Revision+1 {
		t.Errorf("after the race: %+v, want the first edit kept", w)
	}
}

// SPEC 8.10: a freed id is handed out again, but the new row starts at a
// revision no earlier row of that id held, so a form opened on the deleted
// webhook cannot edit the new one.
func TestUpdateWebhookRefusesAReadingOfADeletedWebhookWhoseIDWasReused(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	seal := func(int64) ([]byte, error) { return []byte{1}, nil }
	id, err := s.AddWebhook(ctx, Webhook{Preset: "generic", Host: "old.example", Lang: "en", CreatedBy: "todd"}, seal, t0)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := s.Webhook(ctx, id)
	if err := s.DeleteWebhook(ctx, id); err != nil {
		t.Fatal(err)
	}
	again, err := s.AddWebhook(ctx, Webhook{Preset: "ntfy", Host: "new.example", Lang: "en", CreatedBy: "todd"}, seal, t0.Add(time.Second))
	if err != nil || again != id {
		t.Fatalf("new webhook id %d err %v, want the freed id %d", again, err, id)
	}
	old.Host, old.UpdatedBy = "stale.example", "ann"
	if err := s.UpdateWebhook(ctx, old, []byte{9}, t0); !errors.Is(err, ErrWebhookChanged) {
		t.Errorf("edit from the deleted webhook's reading: err = %v, want ErrWebhookChanged", err)
	}
	if w, _ := s.Webhook(ctx, id); w.Host != "new.example" {
		t.Errorf("the new webhook was overwritten: %+v", w)
	}
}

// A seal that fails leaves no row without an address.
func TestAddWebhookSealFailureLeavesNoRow(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	boom := errors.New("seal failed")
	if _, err := s.AddWebhook(ctx, Webhook{Preset: "discord", Host: "discord.com", Lang: "en", CreatedBy: "todd"},
		func(int64) ([]byte, error) { return nil, boom }, t0); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if all, _ := s.ListWebhooks(ctx); len(all) != 0 {
		t.Errorf("rows after a failed seal: %+v", all)
	}
}

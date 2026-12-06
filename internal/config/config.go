// Package config loads and validates Foreman's settings from environment
// variables (SPEC 3.2). Load reports every problem at once, each as a
// sentence that names the variable.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/toddawhittaker/foreman/internal/secret"
)

// Defaults for variables that have one.
const (
	DefaultDataDir     = "/data"
	DefaultListen      = ":8080"
	DefaultGameID      = 845
	DefaultSessionIdle = 7 * 24 * time.Hour
	DefaultDockerHost  = "unix:///var/run/docker.sock"
	// DefaultGamePort is the host port the game is published on (SPEC 4),
	// used when the public address names no port.
	DefaultGamePort = "34197"
)

// PlaceholderSecretKey is the example key in the operator guide's compose
// file. It is public, so Foreman refuses to seal secrets with it (SPEC 14).
const PlaceholderSecretKey = "replace-with-at-least-32-random-characters"

// Log formats for FOREMAN_LOG_FORMAT (SPEC 3.2, 15.1).
const (
	LogJSON = "json"
	LogText = "text"
)

// Variable names.
const (
	varDataDir          = "FOREMAN_DATA_DIR"
	varHostDataDir      = "FOREMAN_HOST_DATA_DIR"
	varGameUID          = "FOREMAN_GAME_UID"
	varGameGID          = "FOREMAN_GAME_GID"
	varListen           = "FOREMAN_LISTEN"
	varPublicURL        = "FOREMAN_PUBLIC_URL"
	varPublicAddr       = "FOREMAN_PUBLIC_ADDRESS"
	varAuthMethods      = "FOREMAN_AUTH_METHODS"
	varUserHeader       = "FOREMAN_AUTH_USER_HEADER"
	varGroupHeader      = "FOREMAN_AUTH_GROUPS_HEADER"
	varGroup            = "FOREMAN_AUTH_REQUIRED_GROUP"
	varProxies          = "FOREMAN_TRUSTED_PROXIES"
	varSessionIdle      = "FOREMAN_SESSION_IDLE"
	varDockerHost       = "DOCKER_HOST"
	varGameNetwork      = "FOREMAN_GAME_NETWORK"
	varFactorioUser     = "FOREMAN_FACTORIO_USERNAME"
	varFactorioToken    = "FOREMAN_FACTORIO_TOKEN"
	varSecretKey        = "FOREMAN_SECRET_KEY"
	varNetworkContainer = "FOREMAN_GAME_NETWORK_CONTAINER"
	varMCP              = "FOREMAN_MCP"
	varAPI              = "FOREMAN_API"
	varOIDCIssuer       = "FOREMAN_OIDC_ISSUER"
	varOIDCClientID     = "FOREMAN_OIDC_CLIENT_ID"
	varOIDCSecret       = "FOREMAN_OIDC_CLIENT_SECRET" //nolint:gosec // a variable name, not a credential
	varOIDCGroup        = "FOREMAN_OIDC_REQUIRED_GROUP"
	varLogFormat        = "FOREMAN_LOG_FORMAT"
)

// Config is Foreman's validated configuration.
type Config struct {
	DataDir          string
	HostDataDir      string // empty means discover it from the container
	GameUID, GameGID int
	Listen           string
	PublicURL        *url.URL // nil when unset
	// PublicAddress is the host:port players join, shown on the Server page;
	// empty when unset, and then Foreman shows none (it never guesses).
	PublicAddress  string
	AuthLocal      bool
	AuthHeaders    bool
	AuthOIDC       bool
	UserHeader     string // canonical header name
	GroupsHeader   string // canonical header name, may be empty
	RequiredGroup  string
	TrustedProxies []netip.Prefix
	SessionIdle    time.Duration
	DockerHost     string
	GameNetwork    string // the Docker network the game joins; empty means work it out (SPEC 4.4)
	// GameNetworkContainer names the VPN sidecar whose network the game
	// shares; empty means none (SPEC 4.13). It is a container name or ID,
	// and when set, GameNetwork is set too.
	GameNetworkContainer string
	// FactorioUsername and FactorioToken are the portal account from the
	// environment (SPEC 9.11): both set or both empty.
	FactorioUsername, FactorioToken secret.Secret
	// SecretKey seals stored secrets; empty when unset (SPEC 9.11).
	SecretKey secret.Secret
	// MCPForcedOff is FOREMAN_MCP=off: MCP access stays off whatever the
	// admin setting says (SPEC 21.2).
	MCPForcedOff bool
	// APIForcedOff is FOREMAN_API=off: REST API access stays off whatever
	// the admin setting says (SPEC 23.8).
	APIForcedOff bool
	// OIDC is the identity provider's settings; zero unless AuthOIDC
	// (SPEC 12.7).
	OIDC OIDC
	// LogFormat is LogJSON or LogText (SPEC 15.1).
	LogFormat string
}

// SecureCookies reports whether session cookies carry the Secure flag,
// which is when the public URL is https (SPEC 12.8).
func (c *Config) SecureCookies() bool {
	return c.PublicURL != nil && c.PublicURL.Scheme == "https"
}

// PublicOrigin is the public URL's origin as a browser writes it in an
// Origin header: lower case, an IPv6 address in its shortest form and
// without the scheme's default port, so
// https://host:443 matches https://host (SPEC 12.3, 14). It is "" when
// FOREMAN_PUBLIC_URL is unset.
func (c *Config) PublicOrigin() string {
	u := c.PublicURL
	if u == nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		// A browser writes an IP literal in its shortest form.
		host = ip.String()
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && port != map[string]string{"http": "80", "https": "443"}[u.Scheme] {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// Load reads the configuration. getenv is os.LookupEnv in production.
func Load(getenv func(string) (string, bool)) (*Config, error) {
	return load(env{getenv: getenv, readFile: os.ReadFile})
}

func load(e env) (*Config, error) {
	var errs []error
	fail := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	str := func(name, def string) string {
		if v, ok := e.get(name); ok {
			return v
		}
		return def
	}

	c := &Config{
		DataDir:       str(varDataDir, DefaultDataDir),
		HostDataDir:   str(varHostDataDir, ""),
		Listen:        str(varListen, DefaultListen),
		UserHeader:    canonicalHeader(str(varUserHeader, "")),
		GroupsHeader:  canonicalHeader(str(varGroupHeader, "")),
		RequiredGroup: str(varGroup, ""),
		DockerHost:    str(varDockerHost, DefaultDockerHost),
		GameNetwork:   str(varGameNetwork, ""),
		LogFormat:     str(varLogFormat, LogJSON),
	}

	if c.LogFormat != LogJSON && c.LogFormat != LogText {
		fail("%s must be %s or %s, not %q", varLogFormat, LogJSON, LogText, c.LogFormat)
	}

	var err error
	if c.GameUID, err = parseID(e, varGameUID); err != nil {
		errs = append(errs, err)
	}
	if c.GameGID, err = parseID(e, varGameGID); err != nil {
		errs = append(errs, err)
	}

	if err := validateListen(c.Listen); err != nil {
		fail("%s is not a valid listen address (use host:port, for example :8080): %v", varListen, err)
	}

	if raw, ok := e.get(varPublicURL); ok {
		if c.PublicURL, err = parsePublicURL(raw); err != nil {
			fail("%s %v", varPublicURL, err)
		}
	}

	if raw, ok := e.get(varPublicAddr); ok {
		if c.PublicAddress, err = parsePublicAddress(raw); err != nil {
			fail("%s %v", varPublicAddr, err)
		}
	}

	if raw, ok := e.get(varAuthMethods); !ok {
		c.AuthLocal = true
	} else if c.AuthLocal, c.AuthHeaders, c.AuthOIDC, err = parseAuthMethods(raw); err != nil {
		errs = append(errs, err)
	}

	if raw, ok := e.get(varProxies); ok {
		if c.TrustedProxies, err = parseProxies(raw); err != nil {
			errs = append(errs, err)
		}
	}

	if c.AuthHeaders {
		if c.UserHeader == "" {
			fail("%s must be set when %s includes headers", varUserHeader, varAuthMethods)
		}
		if c.GroupsHeader == "" {
			fail("%s must be set when %s includes headers", varGroupHeader, varAuthMethods)
		}
		if c.RequiredGroup == "" {
			fail("%s must be set when %s includes headers; without it anyone the proxy lets through could sign in", varGroup, varAuthMethods)
		}
		if strings.ContainsAny(c.RequiredGroup, "|,") {
			fail("%s cannot contain | or , because group lists are split on them.", varGroup)
		}
		if len(c.TrustedProxies) == 0 {
			fail("%s must list at least one address range when %s includes headers", varProxies, varAuthMethods)
		}
	}

	if c.AuthOIDC {
		loadOIDC(e, c, &errs)
	}

	loadSidecar(e, c, &errs)

	loadSecrets(e, c, &errs)

	c.SessionIdle = DefaultSessionIdle
	if raw, ok := e.get(varSessionIdle); ok {
		if d, err := time.ParseDuration(raw); err != nil || d <= 0 {
			fail("%s must be a positive duration such as 168h, not %q", varSessionIdle, raw)
		} else {
			c.SessionIdle = d
		}
	}

	if raw, ok := e.get(varMCP); ok {
		if raw == "off" {
			c.MCPForcedOff = true
		} else {
			fail("%s may only be off, not %q; leave it unset to let an admin choose", varMCP, raw)
		}
	}
	if raw, ok := e.get(varAPI); ok {
		if raw == "off" {
			c.APIForcedOff = true
		} else {
			fail("%s may only be off, not %q; leave it unset to let an admin choose", varAPI, raw)
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// containerRef is what Docker accepts as a container name; a container ID
// fits it too. It has no colon, so it cannot be a network mode such as
// container:x, and no slash or space.
var containerRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// loadSidecar reads the VPN sidecar's name (SPEC 4.13). The sidecar must be
// on the game network, so that network is then required, even outside a
// container.
func loadSidecar(e env, c *Config, errs *[]error) {
	raw, ok := e.get(varNetworkContainer)
	if !ok {
		return
	}
	if !containerRef.MatchString(raw) {
		*errs = append(*errs, fmt.Errorf("%s must be the name or ID of a container, for example tailscale, not %q", varNetworkContainer, raw))
		return
	}
	if c.GameNetwork == "" {
		*errs = append(*errs, fmt.Errorf("%s must be set when %s is set, because the sidecar must be on the game network", varGameNetwork, varNetworkContainer))
		return
	}
	c.GameNetworkContainer = raw
}

// loadSecrets reads the portal account and the secret key. The messages name
// the variables and never the values.
func loadSecrets(e env, c *Config, errs *[]error) {
	user, haveUser, userErr := e.lookup(varFactorioUser)
	token, haveToken, tokenErr := e.lookupSecret(varFactorioToken)
	for _, err := range []error{userErr, tokenErr} {
		if err != nil {
			*errs = append(*errs, err)
		}
	}
	switch {
	case userErr != nil || tokenErr != nil:
	case haveUser != haveToken:
		*errs = append(*errs, fmt.Errorf("%s and %s must be set together; only one is set", varFactorioUser, varFactorioToken))
	case haveUser:
		c.FactorioUsername, c.FactorioToken = secret.New(user), token
	}

	key, haveKey, err := e.lookupSecret(varSecretKey)
	if err != nil {
		*errs = append(*errs, err)
	}
	if haveKey {
		if key.Reveal() == PlaceholderSecretKey {
			*errs = append(*errs, fmt.Errorf("%s is still the example value from the operator guide; replace it with a random key, for example the output of: openssl rand -hex 32. After changing the key, enter the factorio.com account and the webhook addresses again, since they were sealed with the old key", varSecretKey))
		} else if len(key.Reveal()) < secret.MinKeyLength {
			*errs = append(*errs, fmt.Errorf("%s must be at least %d characters long", varSecretKey, secret.MinKeyLength))
		} else {
			c.SecretKey = key
		}
	}
}

func canonicalHeader(name string) string {
	if name == "" {
		return ""
	}
	return http.CanonicalHeaderKey(strings.TrimSpace(name))
}

func parseID(e env, name string) (int, error) {
	raw, ok := e.get(name)
	if !ok {
		return DefaultGameID, nil
	}
	n, err := strconv.ParseUint(raw, 10, 31)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number above zero, not %q", name, raw)
	}
	if n == 0 {
		return 0, fmt.Errorf("%s must not be 0, because the game would run as root. Use the id of an unprivileged user", name)
	}
	return int(n), nil
}

func validateListen(addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("port %q is not a number from 0 to 65535", port)
	}
	return nil
}

// parsePublicURL reads FOREMAN_PUBLIC_URL. The URL is kept as written,
// since an OpenID Connect provider may compare its callback exactly.
func parsePublicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("must be an absolute http or https URL, for example https://foreman.example.com, not %q", raw)
	}
	for _, r := range u.Hostname() {
		if r > unicode.MaxASCII {
			// A browser sends the punycode form in Origin, which Foreman
			// does not compute: that takes IDNA mapping and a dependency.
			return nil, fmt.Errorf("has the host name %q, which is not plain ASCII. Write the host in its punycode (xn--) form instead, as in xn--bcher-kva.example for bücher.example", u.Hostname())
		}
	}
	return u, nil
}

// parsePublicAddress reads the address players join: a host name or IP
// address, with a port or without one (then the game's own port).
func parsePublicAddress(raw string) (string, error) {
	bad := fmt.Errorf("must be a host name or IP address players can reach, with an optional port, for example factorio.example.com or 203.0.113.7:34197, not %q", raw)
	if strings.ContainsAny(raw, "/@?# \t") {
		return "", bad
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		// No port: the whole value is the host. A bare IPv6 address has colons of its own.
		host, port = raw, DefaultGamePort
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
		if strings.Contains(host, ":") {
			if _, perr := netip.ParseAddr(host); perr != nil {
				return "", bad
			}
		}
	}
	if host == "" || strings.ContainsAny(host, "[]") {
		return "", bad
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", fmt.Errorf("has port %q, which is not a number from 1 to 65535", port)
	}
	return net.JoinHostPort(host, port), nil
}

func parseAuthMethods(raw string) (local, headers, oidc bool, err error) {
	var unknown []string
	count := 0
	for _, m := range strings.Split(raw, ",") {
		m = strings.ToLower(strings.TrimSpace(m))
		switch m {
		case "":
			continue
		case "local":
			local = true
		case "headers":
			headers = true
		case "oidc":
			oidc = true
		default:
			unknown = append(unknown, m)
		}
		count++
	}
	switch {
	case len(unknown) > 0:
		return false, false, false, fmt.Errorf("%s has unknown methods %q; use any of local, headers and oidc", varAuthMethods, strings.Join(unknown, ","))
	case count == 0:
		return false, false, false, fmt.Errorf("%s lists no methods; use any of local, headers and oidc", varAuthMethods)
	}
	return local, headers, oidc, nil
}

// parseProxies accepts address ranges (10.0.0.0/8) and single addresses,
// which become /32 or /128 ranges.
func parseProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var bad []string
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
			continue
		}
		if a, err := netip.ParseAddr(item); err == nil && a.Zone() == "" {
			a = a.Unmap()
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		bad = append(bad, item)
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("%s has entries that are not an address or range (like 10.0.0.0/8): %q", varProxies, strings.Join(bad, ","))
	}
	return out, nil
}

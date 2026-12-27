package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxBody = 16 * 1024

type endpointConfig struct {
	base              *url.URL
	key               string
	readMax           bool
	timeout, interval time.Duration
}
type sample struct {
	remoteID, name string
	values         map[string]any
	observed       time.Time
}

var keyRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,95}$`)

func parseConfig(v map[string]any) (endpointConfig, error) {
	c := endpointConfig{}
	for k, raw := range v {
		switch k {
		case "username", "password", "auth", "token", "api_key", "auth_type", "auth_token", "auth_password", "auth_username":
			if v, ok := raw.(string); raw != nil && (!ok || (v != "" && !(k == "auth_type" && v == "none"))) {
				return c, errors.New("legacy authorized Pantabox API has no documented credential scheme; refusing override")
			}
		}
	}
	raw, ok := v["endpoint"].(string)
	if !ok {
		return c, errors.New("endpoint required")
	}
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u == nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return c, errors.New("endpoint requires HTTP(S) origin, no credentials/path/query")
	}
	if strings.ContainsAny(u.Hostname(), "%\r\n\x00") {
		return c, errors.New("invalid endpoint hostname")
	}
	u.Path = ""
	u.Host = strings.ToLower(u.Host)
	// Canonical explicit default port, IPv6 bracket handling.
	port := u.Port()
	if port == "" {
		if u.Scheme == "http" {
			port = "80"
		} else {
			port = "443"
		}
	}
	n, e := strconv.Atoi(port)
	if e != nil || n < 1 || n > 65535 {
		return c, errors.New("invalid port")
	}
	u.Host = net.JoinHostPort(strings.ToLower(u.Hostname()), strconv.Itoa(n))
	c.base = u
	c.key = value(v, "device_key")
	if !keyRE.MatchString(c.key) {
		return c, errors.New("stable operator device_key required")
	}
	if b, ok := v["read_max_current"]; ok && b != nil {
		var valid bool
		c.readMax, valid = b.(bool)
		if !valid {
			return c, errors.New("read_max_current must be boolean")
		}
	}
	t, e := numeric(v, "timeout_seconds", 10, 2, 30)
	if e != nil {
		return c, e
	}
	c.timeout = time.Duration(t) * time.Second
	i, e := numeric(v, "interval_seconds", 15, 5, 3600)
	if e != nil {
		return c, e
	}
	c.interval = time.Duration(i) * time.Second
	return c, nil
}
func remoteID(c endpointConfig) string {
	h := sha256.Sum256([]byte("pantabox:" + c.base.String() + "\x00" + c.key))
	return "panta-" + hex.EncodeToString(h[:16])
}

// Strict single JSON object, no duplicate keys or case-fold ambiguity.
func oneField(raw []byte, key string) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, e := dec.Token()
	if e != nil || t != json.Delim('{') {
		return nil, errors.New("invalid response object")
	}
	seen := map[string]bool{}
	var out json.RawMessage
	for dec.More() {
		tok, e := dec.Token()
		if e != nil {
			return nil, errors.New("invalid response key")
		}
		k, ok := tok.(string)
		if !ok {
			return nil, errors.New("invalid response key")
		}
		k = strings.ToLower(k)
		if seen[k] {
			return nil, errors.New("duplicate response field")
		}
		seen[k] = true
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil, errors.New("invalid response field")
		}
		if k == key {
			out = value
		}
	}
	if t, e := dec.Token(); e != nil || t != json.Delim('}') || dec.Decode(new(any)) != io.EOF || len(out) == 0 {
		return nil, errors.New("missing or malformed response field")
	}
	return out, nil
}
func readNumber(raw json.RawMessage) (float64, error) {
	if bytes.Equal(raw, []byte("null")) {
		return 0, errors.New("null numeric field")
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		s = string(raw)
	}
	n, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e12 {
		return 0, errors.New("invalid numeric field")
	}
	return n, nil
}
func fetch(ctx context.Context, c endpointConfig, client *http.Client, path, key string) (json.RawMessage, error) {
	u := *c.base
	u.Path = path
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return nil, errors.New("invalid request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	r, e := client.Do(req)
	if e != nil {
		return nil, errors.New("Pantabox source unavailable")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, errors.New("Pantabox source rejected GET")
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if e != nil || len(b) > maxBody {
		return nil, errors.New("source response too large or unavailable")
	}
	return oneField(b, key)
}
func collect(ctx context.Context, c endpointConfig, allow []*net.IPNet) (sample, error) {
	// A bounded group of sequential reads is one collector observation, not an atomic device measurement.
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	cl := &http.Client{Timeout: c.timeout, Transport: &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) { return dialAllowed(ctx, n, a, allow) }}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer cl.CloseIdleConnections()
	raw, e := fetch(ctx, c, cl, "/api/charger/state", "state")
	if e != nil {
		return sample{}, e
	}
	var state string
	if json.Unmarshal(raw, &state) != nil || len(state) != 1 || !strings.Contains("ABCDEF", state) {
		return sample{}, errors.New("unknown IEC charger state")
	}
	raw, e = fetch(ctx, c, cl, "/api/charger/enabled", "enabled")
	if e != nil {
		return sample{}, e
	}
	enabled, e := readNumber(raw)
	if e != nil || enabled < 0 || enabled != math.Trunc(enabled) {
		return sample{}, errors.New("invalid charger enable state")
	}
	raw, e = fetch(ctx, c, cl, "/api/meter/power", "power")
	if e != nil {
		return sample{}, e
	}
	power, e := readNumber(raw)
	if e != nil {
		return sample{}, e
	}
	vals := map[string]any{"cp_state": state, "cp_state_code": int(state[0] - 'A'), "enabled_raw": enabled, "enabled": enabled > 0, "active_power_w": power}
	if c.readMax {
		raw, e = fetch(ctx, c, cl, "/api/charger/maxcurrent", "maxcurrent")
		if e != nil {
			return sample{}, e
		}
		n, e := readNumber(raw)
		if e != nil || n < 0 || n != math.Trunc(n) {
			return sample{}, errors.New("invalid maxcurrent readback")
		}
		vals["configured_max_current_a"] = n
	}
	return sample{remoteID: remoteID(c), name: "INRO Pantabox", values: vals, observed: time.Now().UTC()}, nil
}

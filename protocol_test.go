package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func allowLoop(t *testing.T) []*net.IPNet {
	t.Helper()
	a, e := parseCIDRs("127.0.0.1/32", true)
	if e != nil {
		t.Fatal(e)
	}
	return a
}

type fixtureState struct {
	fail    atomic.Bool
	hits    atomic.Int32
	maxHits atomic.Int32
}

func fixture(t *testing.T, st *fixtureState, state, enabled, power string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("unexpected upstream write")
			w.WriteHeader(405)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected upstream credential")
			w.WriteHeader(403)
			return
		}
		st.hits.Add(1)
		switch r.URL.Path {
		case "/api/charger/state":
			fmt.Fprint(w, state)
		case "/api/charger/enabled":
			fmt.Fprint(w, enabled)
		case "/api/meter/power":
			if st.fail.Load() {
				w.WriteHeader(503)
				return
			}
			fmt.Fprint(w, power)
		case "/api/charger/maxcurrent":
			st.maxHits.Add(1)
			fmt.Fprint(w, `{"maxcurrent":"16"}`)
		default:
			t.Error("unexpected endpoint", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
}
func configFor(raw string) map[string]any {
	return map[string]any{"endpoint": raw, "device_key": "fixture-asset", "interval_seconds": 5, "timeout_seconds": 2}
}
func TestLegacyPantaboxSnapshot(t *testing.T) {
	st := &fixtureState{}
	s := fixture(t, st, `{"state":"C"}`, `{"enabled":"1"}`, `{"power":"-125.5"}`)
	defer s.Close()
	cfg := configFor(s.URL)
	c, e := parseConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	x, e := collect(context.Background(), c, allowLoop(t))
	if e != nil {
		t.Fatal(e)
	}
	if x.values["cp_state"] != "C" || x.values["cp_state_code"] != 2 || x.values["enabled_raw"] != float64(1) || x.values["enabled"] != true || x.values["active_power_w"] != -125.5 || st.hits.Load() != 3 || st.maxHits.Load() != 0 {
		t.Fatal(x.values)
	}
	if _, ok := x.values["configured_max_current_a"]; ok {
		t.Fatal("invented optional value")
	}
	cfg["read_max_current"] = true
	c, _ = parseConfig(cfg)
	x2, e := collect(context.Background(), c, allowLoop(t))
	if e != nil || x2.remoteID != x.remoteID || x2.values["configured_max_current_a"] != float64(16) || st.maxHits.Load() != 1 {
		t.Fatal("optional read or stable identity", e)
	}
	st.fail.Store(true)
	if x, e = collect(context.Background(), c, allowLoop(t)); e == nil || x.values != nil {
		t.Fatal("partial sample leaked")
	}
}
func TestZeroAndMalformed(t *testing.T) {
	cases := []struct {
		s, en, p string
		ok       bool
	}{
		{`{"state":"A"}`, `{"enabled":"0"}`, `{"power":"0"}`, true},
		{`{"State":"B"}`, `{"Enabled":0}`, `{"Power":0}`, true},
		{`{"state":null}`, `{"enabled":"0"}`, `{"power":0}`, false},
		{`{"state":"Z"}`, `{"enabled":"0"}`, `{"power":0}`, false},
		{`{"state":"A","State":"C"}`, `{"enabled":"0"}`, `{"power":0}`, false},
		{`{"state":"A"}`, `{"enabled":null}`, `{"power":0}`, false},
		{`{"state":"A"}`, `{"enabled":true}`, `{"power":0}`, false},
		{`{"state":"A"}`, `{"enabled":0}`, `{"power":"NaN"}`, false},
		{`{"state":"A"}`, `{"enabled":0}`, `{"other":5}`, false},
		{`{"state":"A"}`, `{"enabled":0}`, `{"power":0} {}`, false},
		{`{"state":"A"}`, `{"enabled":0}`, `{"power":0,"power":5}`, false},
	}
	for i, x := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			s := fixture(t, &fixtureState{}, x.s, x.en, x.p)
			defer s.Close()
			c, _ := parseConfig(configFor(s.URL))
			v, e := collect(context.Background(), c, allowLoop(t))
			if x.ok {
				if e != nil || v.values["active_power_w"] != float64(0) || v.values["enabled"] != false {
					t.Fatal("zero lost", e)
				}
			} else if e == nil || v.values != nil {
				t.Fatal("malformed accepted")
			}
		})
	}
}
func TestConfigSecurityAndIdentity(t *testing.T) {
	cfg := configFor("http://127.0.0.1")
	c, e := parseConfig(cfg)
	if e != nil {
		t.Fatal(e)
	}
	cfg["endpoint"] = "http://127.0.0.1:80"
	x, _ := parseConfig(cfg)
	if remoteID(c) != remoteID(x) {
		t.Fatal("noncanonical identity")
	}
	cfg["device_key"] = "different"
	x, _ = parseConfig(cfg)
	if remoteID(c) == remoteID(x) {
		t.Fatal("duplicate identity")
	}
	for _, v := range []map[string]any{{"endpoint": "http://u:p@127.0.0.1", "device_key": "test"}, {"endpoint": "http://127.0.0.1/api/charger/state", "device_key": "test"}, {"endpoint": "http://127.0.0.1?token=x", "device_key": "test"}, {"endpoint": "http://127.0.0.1", "device_key": "test", "username": "fake"}, {"endpoint": "http://127.0.0.1", "device_key": "test", "auth": map[string]any{"type": "basic"}}, {"endpoint": "http://127.0.0.1"}} {
		if _, e := parseConfig(v); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
	var visited atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { visited.Add(1); fmt.Fprint(w, `{"state":"A"}`) }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) }))
	defer redirect.Close()
	c, _ = parseConfig(configFor(redirect.URL))
	if _, e := collect(context.Background(), c, allowLoop(t)); e == nil || visited.Load() != 0 {
		t.Fatal("redirect accepted")
	}
	forbidden, _ := parseCIDRs("192.0.2.1/32", true)
	c, _ = parseConfig(configFor(target.URL))
	if _, e := collect(context.Background(), c, forbidden); e == nil || visited.Load() != 0 {
		t.Fatal("allowlist bypass")
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { visited.Add(1) }))
	defer ts.Close()
	c, _ = parseConfig(configFor(ts.URL))
	if _, e := collect(context.Background(), c, allowLoop(t)); e == nil {
		t.Fatal("untrusted TLS accepted")
	}
}
func TestSDKDiscoveryAndForm(t *testing.T) {
	s := fixture(t, &fixtureState{}, `{"state":"A"}`, `{"enabled":"0"}`, `{"power":"0"}`)
	defer s.Close()
	h := newHandler(sdk.ConnectorInfo{}, allowLoop(t))
	defer h.clearBindings()
	server := httptest.NewServer(sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "pantabox-local", InstanceID: "test"}, h))
	defer server.Close()
	get := func(path string) string {
		r, e := http.Get(server.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	if !strings.Contains(get("/health"), "ok") || !strings.Contains(get("/api/v1/form/config"), "device_key") || !strings.Contains(get("/api/v1/form/config?form_type=CFG"), "remote_id") {
		t.Fatal("SDK form/health")
	}
	cfg := configFor(s.URL)
	v := marshal(cfg)
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: v, Page: 1})
	if e != nil || len(d.List) != 1 {
		t.Fatal(e)
	}
	x := d.List[0]
	var p map[string]string
	json.Unmarshal([]byte(x.ProtocolConfig), &p)
	if p["device_number"] != x.DeviceNumber || p["remote_id"] != x.DeviceNumber {
		t.Fatal("original identity")
	}
	out := get("/api/v1/plugin/device/list?voucher=" + url.QueryEscape(v) + "&page=1")
	if !strings.Contains(out, x.DeviceNumber) || strings.Contains(out, "fixture-asset") {
		t.Fatal("missing discovery or leaking private label")
	}
	if strings.Contains(get("/api/v1/plugin/device/list?voucher="+url.QueryEscape(v)+"&page=2"), "device_name") {
		t.Fatal("pagination")
	}
	cfg["remote_id"] = x.DeviceNumber
	cfg["device_key"] = "mismatch"
	if e := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "fake", AccessToken: "test-token", DeviceConfig: cfg}); e == nil {
		t.Fatal("mismatched identity accepted")
	}
	r, e := http.Post(server.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"test","command":{"set":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	if r.StatusCode < 300 {
		t.Fatal("write command accepted")
	}
}

type lifeEvent struct {
	id, token string
	online    bool
}

func TestMockPlatformLifecycle(t *testing.T) {
	st := &fixtureState{}
	s := fixture(t, st, `{"state":"C"}`, `{"enabled":"1"}`, `{"power":"125.5"}`)
	defer s.Close()
	cfg := configFor(s.URL)
	c, _ := parseConfig(cfg)
	id := remoteID(c)
	var mu sync.Mutex
	token := "token-A"
	present := true
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime-only" || r.URL.Path != "/api/v1/plugin/service/access/list" {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		devices := []map[string]any{}
		if present {
			devices = append(devices, map[string]any{"id": "bound", "device_number": "namespaced", "protocol_config": map[string]any{"remote_id": id, "device_number": id, "endpoint": "http://169.254.169.254"}, "voucher": map[string]any{"username": token}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"voucher": cfg, "devices": devices}}})
	}))
	defer platform.Close()
	info := sdk.ConnectorInfo{ServiceIdentifier: "pantabox-local", RuntimeToken: "runtime-only", BackendURL: platform.URL}
	h := newHandler(info, allowLoop(t))
	defer h.clearBindings()
	cl := sdk.NewPlatformClient(info, nil)
	got := make(chan lifeEvent, 20)
	h.sink = func(id, token string, s *sample) error { got <- lifeEvent{id, token, s != nil}; return nil }
	expect := func(token string, online bool) {
		select {
		case v := <-got:
			if v.id != "bound" || v.token != token || v.online != online {
				t.Fatal(v)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("missing lifecycle event")
		}
	}
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	b, _ := h.snapshot()
	if value(b["bound"], "device_number") != id || value(b["bound"], "endpoint") != s.URL {
		t.Fatal("identity or voucher precedence")
	}
	expect("token-A", true)
	st.fail.Store(true)
	expect("token-A", false)
	st.fail.Store(false)
	expect("token-A", true)
	mu.Lock()
	token = "token-B"
	mu.Unlock()
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	expect("token-B", true)
	mu.Lock()
	present = false
	mu.Unlock()
	if e := reconcileOnce(context.Background(), cl, h); e != nil {
		t.Fatal(e)
	}
	if b, _ := h.snapshot(); len(b) != 0 {
		t.Fatal("unbind left worker")
	}
	select {
	case <-got:
		t.Fatal("publish after unbind")
	case <-time.After(5200 * time.Millisecond):
	}
}

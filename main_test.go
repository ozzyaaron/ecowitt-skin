package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testProxy(t *testing.T) *Proxy {
	t.Helper()
	return NewProxy(Config{
		EcowittURL: "",
		DeviceID:   "12345",
		ListenAddr: ":0",
	})
}

func TestStatusNotLoggedIn(t *testing.T) {
	proxy := testProxy(t)
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"loggedIn":false`) {
		t.Errorf("expected loggedIn:false, got: %s", w.Body.String())
	}
}

func TestStatusRejectsPost(t *testing.T) {
	proxy := testProxy(t)
	req := httptest.NewRequest(http.MethodPost, "/api/status", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 405 {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestRequireAuth(t *testing.T) {
	proxy := testProxy(t)
	req := httptest.NewRequest(http.MethodGet, "/api/home", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 401 {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestRequireAuthRejectsPost(t *testing.T) {
	proxy := testProxy(t)
	req := httptest.NewRequest(http.MethodPost, "/api/home", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 405 {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestLoginRejectsGet(t *testing.T) {
	proxy := testProxy(t)
	req := httptest.NewRequest(http.MethodGet, "/api/login", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 405 {
		t.Errorf("expected 405, got %d", w.Code)
	}
}

func TestLoginMissingFields(t *testing.T) {
	proxy := testProxy(t)
	body := strings.NewReader("email=test")
	req := httptest.NewRequest(http.MethodPost, "/api/login", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 400 {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestLoginAndProxy(t *testing.T) {
	ecowitt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/site/login":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "account=test") {
				t.Errorf("expected account in body, got: %s", body)
			}
			w.Header().Set("Set-Cookie", "session=abc123; Path=/")
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"errcode":"0","errmsg":"OK"}`))
		case "/index/home":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "device_id=12345") {
				t.Errorf("expected device_id, got: %s", body)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"errcode":"0","data":{"tempin":{}}}`))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer ecowitt.Close()

	proxy := NewProxy(Config{
		EcowittURL: ecowitt.URL,
		DeviceID:   "12345",
		ListenAddr: ":0",
	})

	// Login
	loginBody := strings.NewReader("email=test&password=pass")
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", loginBody)
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginW := httptest.NewRecorder()
	proxy.ServeHTTP(loginW, loginReq)

	if loginW.Code != 200 {
		t.Fatalf("login: expected 200, got %d: %s", loginW.Code, loginW.Body.String())
	}

	// Now /api/home should work
	req := httptest.NewRequest(http.MethodGet, "/api/home", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "tempin") {
		t.Errorf("expected sensor data, got: %s", w.Body.String())
	}

	// Status should show logged in
	statusReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	statusW := httptest.NewRecorder()
	proxy.ServeHTTP(statusW, statusReq)
	if !strings.Contains(statusW.Body.String(), `"loggedIn":true`) {
		t.Errorf("expected loggedIn:true, got: %s", statusW.Body.String())
	}
}

func TestLoginBadCredentials(t *testing.T) {
	ecowitt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"errcode":"40001","errmsg":"wrong password"}`))
	}))
	defer ecowitt.Close()

	proxy := NewProxy(Config{
		EcowittURL: ecowitt.URL,
		DeviceID:   "12345",
		ListenAddr: ":0",
	})

	loginBody := strings.NewReader("email=test&password=wrong")
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", loginBody)
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, loginReq)

	if w.Code != 401 {
		t.Errorf("expected 401, got %d", w.Code)
	}
	// Should not leak upstream error details
	if strings.Contains(w.Body.String(), "wrong password") {
		t.Errorf("should not leak upstream error: %s", w.Body.String())
	}
}

func TestSessionExpiry(t *testing.T) {
	ecowitt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user/site/login":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"errcode":"0","errmsg":"OK"}`))
		case "/index/home":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"errcode":"10000","errmsg":"session invalid"}`))
		}
	}))
	defer ecowitt.Close()

	proxy := NewProxy(Config{
		EcowittURL: ecowitt.URL,
		DeviceID:   "12345",
		ListenAddr: ":0",
	})

	// Login first
	loginBody := strings.NewReader("email=test&password=pass")
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", loginBody)
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	proxy.ServeHTTP(httptest.NewRecorder(), loginReq)

	// Home should return 401 because upstream says session invalid
	req := httptest.NewRequest(http.MethodGet, "/api/home", nil)
	w := httptest.NewRecorder()
	proxy.ServeHTTP(w, req)

	if w.Code != 401 {
		t.Errorf("expected 401 on expired session, got %d", w.Code)
	}

	// Status should now show not logged in
	statusReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	statusW := httptest.NewRecorder()
	proxy.ServeHTTP(statusW, statusReq)
	if !strings.Contains(statusW.Body.String(), `"loggedIn":false`) {
		t.Errorf("expected loggedIn:false after expiry, got: %s", statusW.Body.String())
	}
}

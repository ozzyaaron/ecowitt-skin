package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed dist/*
var frontendFS embed.FS

const (
	maxResponseBytes              = 10 * 1024 * 1024 // 10 MB
	ecowittErrSessionInvalid      = "10000"
	ecowittErrSessionExpired      = "42002"
	loginCooldown                 = 2 * time.Second
)

type Config struct {
	EcowittURL string
	DeviceID   string
	ListenAddr string
}

type Proxy struct {
	config        Config
	mux           *http.ServeMux
	client        *http.Client
	mu            sync.RWMutex
	loggedIn      bool
	lastLoginAttempt time.Time
}

func NewProxy(cfg Config) *Proxy {
	jar, err := cookiejar.New(nil)
	if err != nil {
		log.Fatalf("Failed to create cookie jar: %v", err)
	}
	p := &Proxy{
		config: cfg,
		mux:    http.NewServeMux(),
		client: &http.Client{Timeout: 15 * time.Second, Jar: jar},
	}

	p.mux.HandleFunc("/api/login", p.handleLogin)
	p.mux.HandleFunc("/api/status", p.handleStatus)
	p.mux.HandleFunc("/api/home", p.requireAuth(p.handleHome))
	p.mux.HandleFunc("/api/data", p.requireAuth(p.handleData))
	p.mux.HandleFunc("/api/device", p.requireAuth(p.handleDeviceInfo))
	p.mux.HandleFunc("/api/devices", p.requireAuth(p.handleDevices))

	distFS, err := fs.Sub(frontendFS, "dist")
	if err != nil {
		log.Fatal(err)
	}
	fileServer := http.FileServer(http.FS(distFS))
	p.mux.Handle("/", fileServer)

	return p
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mux.ServeHTTP(w, r)
}

func (p *Proxy) requireAuth(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p.mu.RLock()
		ok := p.loggedIn
		p.mu.RUnlock()
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"errcode": "401", "errmsg": "Not logged in",
			})
			return
		}
		handler(w, r)
	}
}

func (p *Proxy) login(email, password string) error {
	form := url.Values{
		"account":  {email},
		"password": {password},
	}

	resp, err := p.client.PostForm(p.config.EcowittURL+"/user/site/login", form)
	if err != nil {
		log.Printf("Login request error: %v", err)
		return fmt.Errorf("unable to connect to Ecowitt")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		log.Printf("Login response read error: %v", err)
		return fmt.Errorf("unable to read login response")
	}

	var result struct {
		ErrCode string `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		log.Printf("Login response parse error: %v", err)
		return fmt.Errorf("unexpected response from Ecowitt")
	}

	if result.ErrCode != "0" {
		return fmt.Errorf("invalid email or password")
	}

	p.mu.Lock()
	p.loggedIn = true
	p.mu.Unlock()

	log.Println("Logged in to Ecowitt successfully")
	return nil
}

func (p *Proxy) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Rate limit
	p.mu.Lock()
	if time.Since(p.lastLoginAttempt) < loginCooldown {
		p.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"errcode": "429", "errmsg": "Please wait before trying again",
		})
		return
	}
	p.lastLoginAttempt = time.Now()
	p.mu.Unlock()

	// Only read from POST body, not query params
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"errcode": "400", "errmsg": "Invalid request",
		})
		return
	}
	email := r.PostFormValue("email")
	password := r.PostFormValue("password")

	if email == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"errcode": "400", "errmsg": "Email and password required",
		})
		return
	}

	if err := p.login(email, password); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"errcode": "401", "errmsg": err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"errcode": "0", "errmsg": "OK",
	})
}

func (p *Proxy) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	p.mu.RLock()
	ok := p.loggedIn
	p.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]bool{"loggedIn": ok})
}

func (p *Proxy) proxyPost(w http.ResponseWriter, ecowittPath string, formData url.Values) {
	req, err := http.NewRequest(http.MethodPost, p.config.EcowittURL+ecowittPath, strings.NewReader(formData.Encode()))
	if err != nil {
		log.Printf("Proxy request build error: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"errcode": "500", "errmsg": "Internal error",
		})
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.client.Do(req)
	if err != nil {
		log.Printf("Proxy upstream error for %s: %v", ecowittPath, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"errcode": "502", "errmsg": "Unable to reach Ecowitt",
		})
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		log.Printf("Proxy response read error for %s: %v", ecowittPath, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"errcode": "502", "errmsg": "Error reading Ecowitt response",
		})
		return
	}

	// Check if session expired
	var check struct {
		ErrCode string `json:"errcode"`
	}
	if json.Unmarshal(body, &check) == nil && (check.ErrCode == ecowittErrSessionInvalid || check.ErrCode == ecowittErrSessionExpired) {
		p.mu.Lock()
		p.loggedIn = false
		p.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"errcode": "401", "errmsg": "Session expired, please log in again",
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func (p *Proxy) handleHome(w http.ResponseWriter, r *http.Request) {
	form := url.Values{"device_id": {p.config.DeviceID}}
	p.proxyPost(w, "/index/home", form)
}

func (p *Proxy) handleData(w http.ResponseWriter, r *http.Request) {
	rangeParam := r.URL.Query().Get("range")
	now := time.Now()
	var sdate time.Time

	switch rangeParam {
	case "1h":
		sdate = now.Add(-1 * time.Hour)
	case "7d":
		sdate = now.Add(-7 * 24 * time.Hour)
	case "30d":
		sdate = now.Add(-30 * 24 * time.Hour)
	default:
		sdate = now.Add(-24 * time.Hour)
	}

	form := url.Values{
		"device_id":  {p.config.DeviceID},
		"sdate":      {sdate.Format("2006/01/02 15:04")},
		"edate":      {now.Format("2006/01/02 15:04")},
		"time_meter": {"1"},
	}
	p.proxyPost(w, "/index/get_data", form)
}

func (p *Proxy) handleDeviceInfo(w http.ResponseWriter, r *http.Request) {
	form := url.Values{"device_id": {p.config.DeviceID}}
	p.proxyPost(w, "/index/get_device_info", form)
}

func (p *Proxy) handleDevices(w http.ResponseWriter, r *http.Request) {
	form := url.Values{"device_id": {p.config.DeviceID}}
	p.proxyPost(w, "/index/get_devices", form)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	cfg := Config{
		EcowittURL: "https://www.ecowitt.net",
		DeviceID:   os.Getenv("ECOWITT_DEVICE_ID"),
		ListenAddr: os.Getenv("LISTEN_ADDR"),
	}
	if cfg.DeviceID == "" {
		log.Fatal("ECOWITT_DEVICE_ID is required")
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8080"
	}

	proxy := NewProxy(cfg)

	// Auto-login if credentials provided via env (not stored after use)
	email := os.Getenv("ECOWITT_EMAIL")
	password := os.Getenv("ECOWITT_PASSWORD")
	if email != "" && password != "" {
		if err := proxy.login(email, password); err != nil {
			log.Printf("Auto-login failed: %v (you can login via the UI)", err)
		}
	}

	srv := &http.Server{
		Addr:         cfg.ListenAddr,
		Handler:      proxy,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	fmt.Printf("Listening on %s\n", cfg.ListenAddr)
	log.Fatal(srv.ListenAndServe())
}

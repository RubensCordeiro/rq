package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

const goodToken = "test-token"

const sampleProgress = `{"player":{"email_address":"fixture@example.com"},"xp":{"total":240},"streak":{"enabled":true,"count":3,"longest":5,"rest_weeks":1,"week":{"start":"2026-12-07","active_days":1,"goal":2}},"realms":[{"id":"workshop","title":"Workshop","state":"In progress","quests_cleared":1,"quests_required":5,"xp_earned":120,"xp_available":900,"quests":[{"id":"workshop/shell-and-scripts","title":"Shell and Scripts","state":"In progress","next_stage":"S3"}]}]}`

func newKitsHandler(catalog []byte, kitsDir string) http.Handler {
	mux := http.NewServeMux()
	if kitsDir != "" {
		mux.Handle("GET /kits/", http.StripPrefix("/kits/", http.FileServer(http.Dir(kitsDir))))
	} else {
		mux.HandleFunc("GET /kits/catalog.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(catalog)
		})
	}
	mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`)
	})
	mux.HandleFunc("GET /api/v1/progress", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, sampleProgress)
	})
	var mu sync.Mutex
	seen := map[[32]byte]bool{}
	passed := map[string]bool{}
	mux.HandleFunc("POST /api/v1/results", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		var file struct {
			Challenge string `json:"challenge"`
			Status    string `json:"status"`
			Stages    []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"stages"`
		}
		if err != nil || json.Unmarshal(body, &file) != nil || file.Challenge == "" || file.Status == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"error":"the body is not a results file"}`)
			return
		}
		hash := sha256.Sum256(body)
		mu.Lock()
		duplicate := seen[hash]
		seen[hash] = true
		attempt := len(seen)
		debriefs := []any{}
		for _, s := range file.Stages {
			url := "/challenges/" + file.Challenge + "/debrief/" + s.ID
			if s.Status == "pass" && !passed[url] {
				passed[url] = true
				debriefs = append(debriefs, map[string]any{"stage": s.ID, "url": url, "new": true})
			}
		}
		mu.Unlock()
		state, awarded := "in_progress", 0
		if file.Status == "pass" {
			state, awarded = "cleared", 110
		}
		reply := map[string]any{
			"attempt_id": attempt,
			"duplicate":  duplicate,
			"status":     file.Status,
			"quest":      map[string]any{"id": file.Challenge, "state": state},
			"xp":         map[string]any{"awarded": awarded, "total": awarded},
			"debriefs":   debriefs,
		}
		json.NewEncoder(w).Encode(reply)
	})
	return mux
}

func withSwitches(next http.Handler, fail, reject string) (http.Handler, error) {
	failCode, count, err := parseSwitch("-fail", fail)
	if err != nil {
		return nil, err
	}
	left := 0
	if fail != "" {
		if left, err = strconv.Atoi(count); err != nil {
			return nil, fmt.Errorf("-fail wants <code>:<n>, got %q", fail)
		}
	}
	rejectCode, reason, err := parseSwitch("-reject", reject)
	if err != nil {
		return nil, err
	}
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/results" {
			mu.Lock()
			failing := left > 0
			if failing {
				left--
			}
			mu.Unlock()
			if failing {
				w.WriteHeader(failCode)
				return
			}
			if reject != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(rejectCode)
				json.NewEncoder(w).Encode(map[string]string{"error": reason})
				return
			}
		}
		next.ServeHTTP(w, r)
	}), nil
}

const fakeDeviceCode = "test-device-code"

func withDevice(next http.Handler, mode string) (http.Handler, error) {
	var script []string
	switch mode {
	case "":
		return next, nil
	case "ok":
		script = []string{"authorization_pending", "authorization_pending", ""}
	case "slow":
		script = []string{"slow_down", ""}
	case "deny":
		script = []string{"access_denied"}
	case "expire":
		script = []string{"expired_token"}
	default:
		return nil, fmt.Errorf("-device wants ok, deny, expire or slow, got %q", mode)
	}
	var mu sync.Mutex
	polls := 0
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/api/v1/device/code" && r.URL.Path != "/api/v1/device/token") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/device/code" {
			json.NewEncoder(w).Encode(map[string]any{
				"device_code":      fakeDeviceCode,
				"user_code":        "TEST-CODE",
				"verification_uri": "http://" + r.Host + "/device",
				"expires_in":       600,
				"interval":         1,
			})
			return
		}
		var body struct {
			DeviceCode string `json:"device_code"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
		if body.DeviceCode != fakeDeviceCode {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		mu.Lock()
		answer := script[min(polls, len(script)-1)]
		polls++
		mu.Unlock()
		if answer == "" {
			fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","label":"laptop"}`, goodToken)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `{"error":%q}`, answer)
	}), nil
}

func parseSwitch(name, value string) (int, string, error) {
	if value == "" {
		return 0, "", nil
	}
	head, rest, ok := strings.Cut(value, ":")
	code, err := strconv.Atoi(head)
	if !ok || err != nil || code < 100 || code > 599 {
		return 0, "", fmt.Errorf("%s wants <code>:<value>, got %q", name, value)
	}
	return code, rest, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on")
	catalogPath := flag.String("catalog", "rqkit/testdata/catalog/catalog.json", "catalog file to serve at /kits/catalog.json")
	kitsDir := flag.String("kits", "", "folder served under /kits/ (catalog.json and files/); replaces -catalog")
	fail := flag.String("fail", "", "<code>:<n> answers the next n results requests with that code")
	reject := flag.String("reject", "", "<code>:<reason> refuses every results request")
	device := flag.String("device", "", "device login mode: ok, deny, expire or slow")
	flag.Parse()
	var catalog []byte
	if *kitsDir == "" {
		var err error
		if catalog, err = os.ReadFile(*catalogPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	handler, err := withSwitches(newKitsHandler(catalog, *kitsDir), *fail, *reject)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if handler, err = withDevice(handler, *device); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("http://%s\n", l.Addr())
	if err := http.Serve(l, handler); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

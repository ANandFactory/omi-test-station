package anandfactory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testServer(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(srv.URL, "test-token"), srv
}

func TestNew(t *testing.T) {
	c := New("https://example.com/", "tok123")
	if c.baseURL != "https://example.com" {
		t.Errorf("baseURL = %q, want trailing slash stripped", c.baseURL)
	}
	if c.Token() != "tok123" {
		t.Errorf("token = %q", c.Token())
	}
	if c.BaseURL() != "https://example.com" {
		t.Errorf("BaseURL = %q", c.BaseURL())
	}
}

func TestWithTimeout(t *testing.T) {
	c := New("https://example.com", "tok")
	c.WithTimeout(5 * time.Second)
	if c.hc.Timeout != 5*time.Second {
		t.Errorf("timeout = %v", c.hc.Timeout)
	}
}

func TestWithUserAgent(t *testing.T) {
	var gotUA string
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Write([]byte("[]"))
	})
	c.WithUserAgent("omi-station/1.0")
	c.ListProducts(context.Background(), nil)
	if gotUA != "omi-station/1.0" {
		t.Errorf("User-Agent = %q", gotUA)
	}
}

func TestAuthHeader(t *testing.T) {
	var gotAuth string
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte("[]"))
	})
	c.ListProducts(context.Background(), nil)
	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization = %q", gotAuth)
	}
}

func TestRequestID(t *testing.T) {
	var gotID string
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotID = r.Header.Get("X-Request-ID")
		w.Write([]byte("[]"))
	})
	c.ListProducts(context.Background(), nil)
	if gotID == "" {
		t.Error("X-Request-ID was empty")
	}
	if len(gotID) != 16 {
		t.Errorf("X-Request-ID length = %d, want 16 hex chars", len(gotID))
	}
}

func TestAPIError(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"error": "product not found"})
	})
	c.WithRetryPolicy(NoRetry())
	_, err := c.GetProduct(context.Background(), "abc")
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsNotFound(err) {
		t.Errorf("IsNotFound = false for %v", err)
	}
	if !strings.Contains(err.Error(), "product not found") {
		t.Errorf("error = %q", err.Error())
	}
	apiErr := err.(*APIError)
	if apiErr.RequestID == "" {
		t.Error("APIError.RequestID was empty")
	}
}

func TestForbidden(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		json.NewEncoder(w).Encode(map[string]string{"error": "no access"})
	})
	c.WithRetryPolicy(NoRetry())
	_, err := c.ListProducts(context.Background(), nil)
	if !IsForbidden(err) {
		t.Errorf("IsForbidden = false for %v", err)
	}
}

func TestIsRateLimited(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		json.NewEncoder(w).Encode(map[string]string{"error": "rate limited"})
	})
	c.WithRetryPolicy(NoRetry())
	_, err := c.ListProducts(context.Background(), nil)
	if !IsRateLimited(err) {
		t.Errorf("IsRateLimited = false for %v", err)
	}
}

func TestIsConflict(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]string{"error": "duplicate"})
	})
	c.WithRetryPolicy(NoRetry())
	_, err := c.ListProducts(context.Background(), nil)
	if !IsConflict(err) {
		t.Errorf("IsConflict = false for %v", err)
	}
}

func TestRetryOn500(t *testing.T) {
	var attempts int32
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"internal"}`))
			return
		}
		w.Write([]byte(`[]`))
	})
	c.WithRetryPolicy(&RetryPolicy{
		MaxAttempts:  3,
		InitialDelay: 10 * time.Millisecond,
		MaxDelay:     100 * time.Millisecond,
		Multiplier:   2.0,
		RetryableStatus: func(code int) bool {
			return code >= 500
		},
	})
	products, err := c.ListProducts(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(products) != 0 {
		t.Errorf("got %d products", len(products))
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Errorf("attempts = %d, want 3", got)
	}
}

func TestRetryOn429WithRetryAfter(t *testing.T) {
	var attempts int32
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(429)
			w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Write([]byte(`[]`))
	})
	c.WithRetryPolicy(&RetryPolicy{
		MaxAttempts:  3,
		InitialDelay: 10 * time.Millisecond,
		MaxDelay:     5 * time.Second,
		Multiplier:   2.0,
		RetryableStatus: func(code int) bool {
			return code == 429 || code >= 500
		},
	})
	start := time.Now()
	_, err := c.ListProducts(context.Background(), nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
	if elapsed < 900*time.Millisecond {
		t.Errorf("elapsed = %v, expected ≥1s from Retry-After", elapsed)
	}
}

func TestNoRetry(t *testing.T) {
	var attempts int32
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(500)
		w.Write([]byte(`{"error":"fail"}`))
	})
	c.WithRetryPolicy(NoRetry())
	_, err := c.ListProducts(context.Background(), nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Errorf("attempts = %d, want 1 (no retry)", got)
	}
}

func TestRetryPOSTBody(t *testing.T) {
	var attempts int32
	var lastBody string
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		lastBody = body["name"]
		if n == 1 {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"internal"}`))
			return
		}
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(Product{ID: "new", Name: body["name"]})
	})
	c.WithRetryPolicy(&RetryPolicy{
		MaxAttempts:     2,
		InitialDelay:    10 * time.Millisecond,
		MaxDelay:        100 * time.Millisecond,
		Multiplier:      1.0,
		RetryableStatus: func(code int) bool { return code >= 500 },
	})
	p, err := c.CreateProduct(context.Background(), "Retry Me")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Name != "Retry Me" {
		t.Errorf("name = %q", p.Name)
	}
	if lastBody != "Retry Me" {
		t.Errorf("last attempt body = %q, want 'Retry Me' (body not replayed)", lastBody)
	}
}

func TestHookOnRequestAndResponse(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[]`))
	})
	var reqMethod, reqPath string
	var respStatus int
	var respDuration time.Duration
	c.WithHook(Hook{
		OnRequest: func(req *http.Request) {
			reqMethod = req.Method
			reqPath = req.URL.Path
		},
		OnResponse: func(req *http.Request, resp *http.Response, d time.Duration, err error) {
			respStatus = resp.StatusCode
			respDuration = d
		},
	})
	c.ListProducts(context.Background(), nil)
	if reqMethod != "GET" {
		t.Errorf("hook reqMethod = %q", reqMethod)
	}
	if !strings.HasSuffix(reqPath, "/products") {
		t.Errorf("hook reqPath = %q", reqPath)
	}
	if respStatus != 200 {
		t.Errorf("hook respStatus = %d", respStatus)
	}
	if respDuration <= 0 {
		t.Errorf("hook respDuration = %v", respDuration)
	}
}

func TestMultipleHooks(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[]`))
	})
	var order []string
	c.WithHook(Hook{OnRequest: func(req *http.Request) { order = append(order, "hook1") }})
	c.WithHook(Hook{OnRequest: func(req *http.Request) { order = append(order, "hook2") }})
	c.ListProducts(context.Background(), nil)
	if len(order) != 2 || order[0] != "hook1" || order[1] != "hook2" {
		t.Errorf("hook order = %v", order)
	}
}

func TestListProducts(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/products" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		json.NewEncoder(w).Encode([]Product{
			{ID: "p1", Name: "Omi CV1"},
			{ID: "p2", Name: "Omi CV2"},
		})
	})
	products, err := c.ListProducts(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(products) != 2 {
		t.Fatalf("got %d products", len(products))
	}
	if products[0].Name != "Omi CV1" {
		t.Errorf("name = %q", products[0].Name)
	}
}

func TestGetProduct(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/products/p1") {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(ProductDetail{
			Product:       &Product{ID: "p1", Name: "Omi"},
			RevisionCount: 3,
			StationCount:  2,
		})
	})
	detail, err := c.GetProduct(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Product.Name != "Omi" {
		t.Errorf("name = %q", detail.Product.Name)
	}
	if detail.RevisionCount != 3 {
		t.Errorf("revision_count = %d", detail.RevisionCount)
	}
}

func TestCreateProduct(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["name"] != "New Product" {
			t.Errorf("name = %q", body["name"])
		}
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(Product{ID: "new-id", Name: "New Product"})
	})
	p, err := c.CreateProduct(context.Background(), "New Product")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "new-id" {
		t.Errorf("id = %q", p.ID)
	}
}

func TestListStations(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]Station{
			{ID: "s1", Location: "Factory A"},
		})
	})
	stations, err := c.ListStations(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(stations) != 1 || stations[0].Location != "Factory A" {
		t.Errorf("stations = %+v", stations)
	}
}

func TestListReleases(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/programs/prog1/releases") {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode([]Release{
			{ID: "r1", Version: "v1.0.0", Status: "published"},
		})
	})
	releases, err := c.ListReleases(context.Background(), "prog1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 1 || releases[0].Version != "v1.0.0" {
		t.Errorf("releases = %+v", releases)
	}
}

func TestLatestRelease(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/latest") {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(Release{ID: "r2", Version: "v2.0.0", Status: "published"})
	})
	rel, err := c.LatestRelease(context.Background(), "prog1")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v2.0.0" {
		t.Errorf("version = %q", rel.Version)
	}
}

func TestPublishRelease(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		if !strings.HasSuffix(r.URL.Path, "/publish") {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": "published",
			"release": Release{ID: "r1", Status: "published"},
		})
	})
	rel, err := c.PublishRelease(context.Background(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Status != "published" {
		t.Errorf("status = %q", rel.Status)
	}
}

func TestListDevices(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("product"); q != "prod1" {
			t.Errorf("product query = %q", q)
		}
		json.NewEncoder(w).Encode([]Device{
			{ID: "d1", Serial: "OMI-001"},
		})
	})
	devices, err := c.ListDevices(context.Background(), "prod1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Serial != "OMI-001" {
		t.Errorf("devices = %+v", devices)
	}
}

func TestLookupDevice(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("serial") != "OMI-001" {
			t.Errorf("serial = %q", r.URL.Query().Get("serial"))
		}
		json.NewEncoder(w).Encode(Device{ID: "d1", Serial: "OMI-001"})
	})
	dev, err := c.LookupDevice(context.Background(), DeviceLookupParams{Serial: "OMI-001"})
	if err != nil {
		t.Fatal(err)
	}
	if dev.Serial != "OMI-001" {
		t.Errorf("serial = %q", dev.Serial)
	}
}

func TestDownloadToFile(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="firmware.bin"`)
		w.Write([]byte("binary-data"))
	})
	dest := filepath.Join(t.TempDir(), "dl.bin")
	err := c.DownloadStationBinary(context.Background(), "s1", "linux-amd64", dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "binary-data" {
		t.Errorf("data = %q", data)
	}
}

func TestUploadRun(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		if !strings.Contains(r.URL.Path, "/stations/s1/runs") {
			t.Errorf("path = %s", r.URL.Path)
		}
		ct := r.Header.Get("Content-Type")
		if !strings.Contains(ct, "multipart") {
			t.Errorf("content-type = %s", ct)
		}
		r.ParseMultipartForm(10 << 20)
		if _, _, err := r.FormFile("manifest"); err != nil {
			t.Errorf("no manifest file: %v", err)
		}
		json.NewEncoder(w).Encode(TestRun{RunID: "run-1", Verdict: "PASS"})
	})

	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	os.WriteFile(manifestPath, []byte(`{"version":"2.0"}`), 0644)

	run, err := c.UploadRun(context.Background(), "s1", manifestPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if run.Verdict != "PASS" {
		t.Errorf("verdict = %q", run.Verdict)
	}
}

func TestWhoAmI(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/me" {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(Identity{
			TokenType: "org",
			OrgName:   "Based Hardware",
		})
	})
	id, err := c.WhoAmI(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id.OrgName != "Based Hardware" {
		t.Errorf("org = %q", id.OrgName)
	}
}

func TestGetStats(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Stats{
			Stations: 5,
			TestRuns: 100,
			Passed:   90,
			Failed:   10,
		})
	})
	stats, err := c.GetStats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Stations != 5 || stats.TestRuns != 100 {
		t.Errorf("stats = %+v", stats)
	}
}

func TestDeleteProduct(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("method = %s", r.Method)
		}
		w.WriteHeader(200)
		w.Write([]byte(`{"ok":true}`))
	})
	err := c.DeleteProduct(context.Background(), "p1")
	if err != nil {
		t.Fatal(err)
	}
}

func TestContextCancellation(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		w.Write([]byte("[]"))
	})
	c.WithRetryPolicy(NoRetry())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.ListProducts(ctx, nil)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestBuildStation(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("method = %s", r.Method)
		}
		if !strings.Contains(r.URL.Path, "/build/linux-amd64") {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.Write([]byte(`{"status":"building"}`))
	})
	resp, err := c.BuildStation(context.Background(), "s1", "linux-amd64", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != "building" {
		t.Errorf("resp.Status = %s, want building", resp.Status)
	}
}

func TestListPatches(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]RevisionPatch{
			{ID: "patch1", Subject: "Fix BOM", Status: "draft"},
		})
	})
	patches, err := c.ListPatches(context.Background(), "rev1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(patches) != 1 || patches[0].Subject != "Fix BOM" {
		t.Errorf("patches = %+v", patches)
	}
}

func TestListRoles(t *testing.T) {
	c, _ := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]Role{
			{ID: "role_product_admin", Name: "Product Admin"},
			{ID: "role_manufacturer", Name: "Manufacturer"},
		})
	})
	roles, err := c.ListRoles(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Errorf("got %d roles", len(roles))
	}
}

func TestDefaultRetryPolicy(t *testing.T) {
	p := DefaultRetryPolicy()
	if p.MaxAttempts != 3 {
		t.Errorf("MaxAttempts = %d", p.MaxAttempts)
	}
	if p.InitialDelay != 500*time.Millisecond {
		t.Errorf("InitialDelay = %v", p.InitialDelay)
	}
	if !p.Jitter {
		t.Error("Jitter should be true by default")
	}
	if !p.RetryableStatus(500) {
		t.Error("500 should be retryable")
	}
	if !p.RetryableStatus(429) {
		t.Error("429 should be retryable")
	}
	if p.RetryableStatus(404) {
		t.Error("404 should not be retryable")
	}
	if p.RetryableStatus(200) {
		t.Error("200 should not be retryable")
	}
}

func TestNoRetryPolicy(t *testing.T) {
	p := NoRetry()
	if p.MaxAttempts != 1 {
		t.Errorf("MaxAttempts = %d, want 1", p.MaxAttempts)
	}
}

func TestTransportBackoff(t *testing.T) {
	tr := &transport{
		retry: &RetryPolicy{
			InitialDelay: 100 * time.Millisecond,
			MaxDelay:     10 * time.Second,
			Multiplier:   2.0,
			Jitter:       false,
		},
	}
	d1 := tr.backoff(tr.retry, 1, nil)
	if d1 != 100*time.Millisecond {
		t.Errorf("backoff(1) = %v, want 100ms", d1)
	}
	d2 := tr.backoff(tr.retry, 2, nil)
	if d2 != 200*time.Millisecond {
		t.Errorf("backoff(2) = %v, want 200ms", d2)
	}
	d3 := tr.backoff(tr.retry, 3, nil)
	if d3 != 400*time.Millisecond {
		t.Errorf("backoff(3) = %v, want 400ms", d3)
	}
}

func TestTransportBackoffCap(t *testing.T) {
	tr := &transport{
		retry: &RetryPolicy{
			InitialDelay: 1 * time.Second,
			MaxDelay:     500 * time.Millisecond,
			Multiplier:   10.0,
			Jitter:       false,
		},
	}
	d := tr.backoff(tr.retry, 5, nil)
	if d > 500*time.Millisecond {
		t.Errorf("backoff exceeded MaxDelay: %v", d)
	}
}

func TestGenerateRequestID(t *testing.T) {
	id1 := generateRequestID()
	id2 := generateRequestID()
	if id1 == id2 {
		t.Error("generated same request ID twice")
	}
	if len(id1) != 16 {
		t.Errorf("request ID length = %d", len(id1))
	}
}

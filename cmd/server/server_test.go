package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/davidaparicio/gokvs/internal"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus"
)

func setupRouter() *mux.Router {
	r := mux.NewRouter()
	r.HandleFunc("/v1/{key}", keyValueGetHandler).Methods("GET")
	r.HandleFunc("/v1/{key}", keyValuePutHandler).Methods("PUT")
	r.HandleFunc("/v1/{key}", keyValueDeleteHandler).Methods("DELETE")
	return r
}

func TestKeyValueHandlers(t *testing.T) {
	// Initialize metrics with a new registry
	reg := prometheus.NewRegistry()
	m = internal.NewMetrics(reg)
	var err error
	transact, err = internal.NewTransactionLogger("/tmp/test-transactions.log")
	if err != nil {
		t.Fatalf("Failed to create transaction logger: %v", err)
	}
	transact.Run()
	defer func() {
		if err := transact.Close(); err != nil {
			t.Errorf("Failed to close transaction logger: %v", err)
		}
	}()

	router := setupRouter()

	tests := []struct {
		name          string
		method        string
		key           string
		value         string
		expectedCode  int
		expectedValue string
	}{
		{
			name:          "Put value",
			method:        "PUT",
			key:           "test-key",
			value:         "test-value",
			expectedCode:  http.StatusCreated,
			expectedValue: "",
		},
		{
			name:          "Get existing value",
			method:        "GET",
			key:           "test-key",
			expectedCode:  http.StatusOK,
			expectedValue: "test-value",
		},
		{
			name:          "Delete value",
			method:        "DELETE",
			key:           "test-key",
			expectedCode:  http.StatusOK,
			expectedValue: "",
		},
		{
			name:          "Get deleted value",
			method:        "GET",
			key:           "test-key",
			expectedCode:  http.StatusNotFound,
			expectedValue: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req *http.Request
			var err error

			switch tt.method {
			case "PUT":
				req, err = http.NewRequest(tt.method, "/v1/"+tt.key, bytes.NewBufferString(tt.value))
			default:
				req, err = http.NewRequest(tt.method, "/v1/"+tt.key, nil)
			}

			if err != nil {
				t.Fatal(err)
			}

			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, req)

			if status := rr.Code; status != tt.expectedCode {
				t.Errorf("handler returned wrong status code: got %v want %v",
					status, tt.expectedCode)
			}

			if tt.expectedValue != "" && rr.Body.String() != tt.expectedValue {
				t.Errorf("handler returned unexpected body: got %v want %v",
					rr.Body.String(), tt.expectedValue)
			}
		})
	}
}

func TestPutValueTooLarge(t *testing.T) {
	reg := prometheus.NewRegistry()
	m = internal.NewMetrics(reg)

	router := setupRouter()

	body := bytes.Repeat([]byte("x"), internal.MaxValueBytes+1)
	req, err := http.NewRequest("PUT", "/v1/too-large", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusRequestEntityTooLarge {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusRequestEntityTooLarge)
	}
	if _, err := internal.Get("too-large"); err == nil {
		t.Error("oversized value was stored")
	}
}

func TestHealthCheck(t *testing.T) {
	router := setupRouter()
	router.HandleFunc("/healthz", checkMuxHandler)

	req, err := http.NewRequest("GET", "/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}

	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusOK)
	}

	expected := "imok\n"
	if rr.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			rr.Body.String(), expected)
	}
}

// TestGetValueIsNotRenderedAsHTML ensures stored values are served as plain
// text, so a browser never executes markup saved by another client.
func TestGetValueIsNotRenderedAsHTML(t *testing.T) {
	m = internal.NewMetrics(prometheus.NewRegistry())

	const key, value = "html-key", "<script>alert(1)</script>"
	if err := internal.Put(key, value); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := internal.Delete(key); err != nil {
			t.Errorf("Failed to delete key: %v", err)
		}
	}()

	req := httptest.NewRequest(http.MethodGet, "/v1/"+key, nil)
	rr := httptest.NewRecorder()
	setupRouter().ServeHTTP(rr, req)

	res := rr.Result()
	if got, want := res.Header.Get("Content-Type"), "text/plain; charset=utf-8"; got != want {
		t.Errorf("Content-Type: got %q want %q", got, want)
	}
	if got, want := res.Header.Get("X-Content-Type-Options"), "nosniff"; got != want {
		t.Errorf("X-Content-Type-Options: got %q want %q", got, want)
	}
	if got := rr.Body.String(); got != value {
		t.Errorf("body: got %q want %q", got, value)
	}
}

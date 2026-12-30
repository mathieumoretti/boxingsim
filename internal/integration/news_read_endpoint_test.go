//go:build integration

package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/mormm/boxing/internal/auth"
	"github.com/mormm/boxing/internal/db"
	"github.com/mormm/boxing/internal/handler"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/cors"
	"github.com/mormm/boxing/internal/platform/database"
	"github.com/mormm/boxing/internal/store"
)

// setupNewsReadRouter wires /auth/register, /auth/login and the protected
// POST /news/read endpoint over a fresh migrated database (MAT-203).
func setupNewsReadRouter(t *testing.T) (*http.Client, *sql.DB) {
	t.Helper()

	testDB, _ := db.FreshDatabaseWithMigrations(t, "news_read_ep", true)
	if testDB == nil {
		t.Skip("FreshDatabase returned nil - PostgreSQL not available")
	}

	os.Setenv("BOXING_JWT_SECRET", "test-jwt-secret-key-for-integration-tests-only")
	cfg, _ := config.Load()
	if cfg.JWT.Secret == "" {
		cfg.JWT.Secret = "test-jwt-secret-key-for-integration-tests-only"
	}
	authService := auth.NewAuthService(cfg)

	newsStore := store.NewNewsStore(testDB)
	newsReadHandler := handler.NewNewsReadHandler(newsStore, testDB)
	authHandler := handler.NewAuthHandler(&database.PostgresDB{DB: testDB})

	router := mux.NewRouter()
	router.Use(cors.Middleware)
	router.HandleFunc("/auth/register", authHandler.RegisterUser).Methods("POST")
	router.HandleFunc("/auth/login", authHandler.LoginUser).Methods("POST")

	protectedRouter := router.NewRoute().Subrouter()
	protectedRouter.Use(authService.RequireAuth)
	protectedRouter.HandleFunc("/news/read", newsReadHandler.MarkRead).Methods("POST")

	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	client := &http.Client{Transport: roundTripper{serverURL: server.URL}}
	return client, testDB
}

// registerNewsReadUser registers and logs in a fresh user, returning its JWT.
func registerNewsReadUser(t *testing.T, client *http.Client) string {
	t.Helper()
	username := fmt.Sprintf("newsread%d", time.Now().UnixNano())
	email := fmt.Sprintf("newsread%d@example.com", time.Now().UnixNano())

	body, _ := json.Marshal(map[string]string{
		"username":         username,
		"email":            email,
		"password":         "testpassword123",
		"confirm_password": "testpassword123",
	})
	resp, err := client.Do(mustPost(t, client, "/auth/register", body))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	resp.Body.Close()

	loginBody, _ := json.Marshal(map[string]string{
		"username": username,
		"password": "testpassword123",
	})
	lresp, err := client.Do(mustPost(t, client, "/auth/login", loginBody))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer lresp.Body.Close()

	var parsed struct {
		Token string `json:"token"`
		Data  struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(lresp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	token := parsed.Token
	if token == "" {
		token = parsed.Data.Token
	}
	if token == "" {
		t.Fatal("login response contained no token")
	}
	return token
}

func mustPost(t *testing.T, client *http.Client, path string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequest("POST", path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

// TestNewsReadEndpoint_AuthRequired verifies POST /news/read rejects missing
// and invalid tokens (Review Focus #5).
func TestNewsReadEndpoint_AuthRequired(t *testing.T) {
	client, _ := setupNewsReadRouter(t)

	resp, err := client.Do(mustPost(t, client, "/news/read", []byte("{}")))
	if err != nil {
		t.Fatalf("unauthenticated request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	req := mustPost(t, client, "/news/read", []byte("{}"))
	req.Header.Set("Authorization", "Bearer not-a-real-token")
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatalf("invalid-token request: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 with invalid token, got %d", resp2.StatusCode)
	}
}

// TestNewsReadEndpoint_MarksRead verifies an authenticated POST writes the
// per-player row and returns the seen timestamp in the success envelope.
func TestNewsReadEndpoint_MarksRead(t *testing.T) {
	client, testDB := setupNewsReadRouter(t)
	token := registerNewsReadUser(t, client)

	req := mustPost(t, client, "/news/read", []byte("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("authenticated request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	var parsed struct {
		Success bool `json:"success"`
		Data    struct {
			LastSeenNews string `json:"last_seen_news"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !parsed.Success || parsed.Data.LastSeenNews == "" {
		t.Fatalf("expected success envelope with last_seen_news, got %+v", parsed)
	}
	if _, err := time.Parse(time.RFC3339, parsed.Data.LastSeenNews); err != nil {
		t.Fatalf("last_seen_news not RFC3339: %v", err)
	}

	// The row exists for exactly the authenticated player (per-player state).
	ctx := context.Background()
	var count int
	if err := testDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_news_reads`).Scan(&count); err != nil {
		t.Fatalf("count user_news_reads: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 read-state row, got %d", count)
	}
}
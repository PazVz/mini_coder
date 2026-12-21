//go:build integration && browser

package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PazVz/mini_coder/internal/auth"
	"github.com/PazVz/mini_coder/internal/database/dbgen"
	"github.com/PazVz/mini_coder/internal/httpapi"
	"github.com/PazVz/mini_coder/internal/mailer"
	"github.com/PazVz/mini_coder/internal/testutil"
)

type browserMailbox struct {
	mu    sync.Mutex
	links map[string]string
}

func (m *browserMailbox) Send(_ context.Context, to, _, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "http://") {
			m.links[to] = line
		}
	}
	return nil
}

func browserMailSender(t *testing.T, router *http.ServeMux) auth.MailSender {
	t.Helper()
	if os.Getenv("MINICODER_BROWSER_MAILPIT") == "1" {
		sender, err := mailer.NewSMTP(mailer.Config{
			Host:    "127.0.0.1",
			Port:    1025,
			TLSMode: "plain",
			From:    "no-reply@example.test",
		})
		if err != nil {
			t.Fatal(err)
		}
		return sender
	}

	mailbox := &browserMailbox{links: make(map[string]string)}
	// This mailbox exists only in the isolated browser test process.
	router.HandleFunc("GET /__test/mail", func(w http.ResponseWriter, r *http.Request) {
		mailbox.mu.Lock()
		defer mailbox.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"link": mailbox.links[r.URL.Query().Get("email")]})
	})
	return mailbox
}

func TestBrowserAuthFlow(t *testing.T) {
	runBrowserSpec(t, "auth.spec.ts", nil)
}

func TestBrowserPasswordReset(t *testing.T) {
	email := "recover-" + rand.Text() + "@example.test"
	t.Setenv("MINICODER_BROWSER_RECOVERY_EMAIL", email)
	runBrowserSpec(t, "password-reset.spec.ts", func(accounts *auth.Service, queries *dbgen.Queries) {
		user, err := accounts.Setup(t.Context(), browserSetupToken, auth.CreateUserInput{
			Username: "recover-user",
			Email:    email,
			Password: "browser-old-password",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := queries.SetVerifiedEmail(t.Context(), dbgen.SetVerifiedEmailParams{
			ID:    user.ID,
			Email: pgtype.Text{String: email, Valid: true},
		}); err != nil {
			t.Fatal(err)
		}
	})
}

const browserSetupToken = "browser-test-setup-token-with-32-bytes"

func runBrowserSpec(t *testing.T, spec string, seed func(*auth.Service, *dbgen.Queries)) {
	t.Helper()
	pool, migrations := testutil.NewDatabase(t)
	if _, err := migrations.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	accounts, err := auth.NewService(pool, browserSetupToken)
	if err != nil {
		t.Fatal(err)
	}
	if seed != nil {
		seed(accounts, dbgen.New(pool))
	}
	server := httptest.NewUnstartedServer(nil)
	defer server.Close()
	baseURL := "http://" + server.Listener.Addr().String()
	router := http.NewServeMux()
	emails, err := auth.NewEmailService(accounts, auth.EmailConfig{
		Sender:              browserMailSender(t, router),
		PublicURL:           baseURL,
		RegistrationEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(emails.WaitForDeliveries)
	router.Handle("/", httpapi.NewHandler(httpapi.Config{
		Auth:   accounts,
		Users:  accounts,
		Emails: emails,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	server.Config.Handler = router
	server.Start()
	webDir, err := filepath.Abs("../../web")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "npm", "run", "test:e2e", "--", spec)
	command.Dir = webDir
	command.Env = append(os.Environ(), "MINICODER_BROWSER_URL="+baseURL, "MINICODER_BROWSER_SETUP_TOKEN="+browserSetupToken)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("browser test: %v\n%s", err, output)
	}
	t.Log(string(output))
}

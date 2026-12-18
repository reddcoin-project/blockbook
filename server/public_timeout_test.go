//go:build unittest

package server

import (
	"context"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/trezor/blockbook/common"
)

func setupTimeoutTestServer(t *testing.T, requestTimeout time.Duration) *PublicServer {
	parser, _ := setupChain(t)
	s := &PublicServer{
		chainParser:    parser,
		is:             &common.InternalState{},
		requestTimeout: requestTimeout,
	}
	errorPage := template.Must(template.New("base.html").Parse(`{{.Error.Text}}`))
	s.templates = make([]*template.Template, publicTplCount)
	s.templates[errorTpl] = errorPage
	s.templates[errorInternalTpl] = errorPage
	s.htmlTemplates.newTemplateDataWithError = s.newTemplateDataWithError
	s.htmlTemplates.postHtmlTemplateHandler = s.postHtmlTemplateHandler
	return s
}

// A handler that is still running when the request ends must not touch the response,
// otherwise the server crashes with "fatal error: concurrent map writes"
func Test_htmlTemplateHandlerWithTimeout_lateHandler(t *testing.T) {
	tests := []struct {
		name           string
		requestTimeout time.Duration
		cancelRequest  bool
		wantBody       string
	}{
		{"client disconnected", time.Minute, true, "Request cancelled"},
		{"request timeout", 10 * time.Millisecond, false, "Request timeout - operation took too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := setupTimeoutTestServer(t, tt.requestTimeout)
			started := make(chan struct{})
			release := make(chan struct{})
			finished := make(chan struct{})
			h := s.htmlTemplateHandlerWithTimeout(func(w http.ResponseWriter, r *http.Request) (tpl, *TemplateData, error) {
				defer close(finished)
				close(started)
				<-release
				http.Redirect(w, r, "/tx/late", http.StatusFound)
				return noTpl, nil, nil
			})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelRequest {
				go func() {
					<-started
					cancel()
				}()
			}
			w := httptest.NewRecorder()
			h(w, httptest.NewRequest(http.MethodGet, "/spending/tx/0", nil).WithContext(ctx))
			close(release)
			<-finished

			if got := w.Header().Get("Location"); got != "" {
				t.Errorf("late handler changed response headers, Location = %q", got)
			}
			if got := w.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}

func Test_htmlTemplateHandlerWithTimeout_redirect(t *testing.T) {
	s := setupTimeoutTestServer(t, time.Minute)
	h := s.htmlTemplateHandlerWithTimeout(func(w http.ResponseWriter, r *http.Request) (tpl, *TemplateData, error) {
		http.Redirect(w, r, "/tx/abc", http.StatusFound)
		return noTpl, nil, nil
	})
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, "/spending/tx/0", nil))
	if w.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusFound)
	}
	if got := w.Header().Get("Location"); got != "/tx/abc" {
		t.Errorf("Location = %q, want /tx/abc", got)
	}
	if !strings.Contains(w.Body.String(), "/tx/abc") {
		t.Errorf("redirect body missing, got %q", w.Body.String())
	}
}

func Test_htmlTemplateHandlerWithTimeout_panic(t *testing.T) {
	s := setupTimeoutTestServer(t, time.Minute)
	h := s.htmlTemplateHandlerWithTimeout(func(w http.ResponseWriter, r *http.Request) (tpl, *TemplateData, error) {
		w.Header().Set("Location", "/tx/abc")
		panic("test")
	})
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, "/spending/tx/0", nil))
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
	if got := w.Header().Get("Location"); got != "" {
		t.Errorf("Location = %q, want empty", got)
	}
}

// Package proxy is the HTTP handler: it authenticates a request, checks it
// against the key's policy, forwards it with the real token and logs the
// decision.
package proxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/josegonzalez/digitalocean-proxy/config"
	"github.com/josegonzalez/digitalocean-proxy/policy"
	"github.com/josegonzalez/digitalocean-proxy/upstream"
)

// MaxBody is the largest request body the proxy accepts.
const MaxBody = 1 << 20

// Default timeouts.
const (
	DefaultLookupTimeout = 30 * time.Second
	DefaultProxyTimeout  = 60 * time.Second
)

// Decisions written to the decision log.
const (
	decisionAllow       = "allow"
	decisionReject      = "reject"
	decisionWouldReject = "would_reject"
)

// Handler is the proxy.
type Handler struct {
	// Log receives one decision line per request.
	Log zerolog.Logger
	// Now is the clock for pending changes, the snapshot floor and prices.
	Now func() time.Time
	// LookupTimeout bounds the whole lookup phase of a request.
	LookupTimeout time.Duration
	// ProxyTimeout bounds a forwarded request.
	ProxyTimeout time.Duration

	cfg   *config.Config
	up    *upstream.Client
	keys  []*keyState
	proxy *httputil.ReverseProxy
}

// reqState follows one request from the first check to the decision line.
type reqState struct {
	ks        *keyState
	keyName   string
	method    string
	path      string
	decision  string
	reason    string
	status    int
	effect    *policy.Effect
	snapshots *int
	recorded  bool
}

type ctxKey struct{}

// New builds a Handler for cfg.
func New(cfg *config.Config) *Handler {
	h := &Handler{
		Log:           log.Logger,
		Now:           time.Now,
		LookupTimeout: DefaultLookupTimeout,
		ProxyTimeout:  DefaultProxyTimeout,
		cfg:           cfg,
		up:            &upstream.Client{Base: cfg.UpstreamURL, HTTP: &http.Client{}},
	}
	for _, key := range cfg.Keys {
		h.keys = append(h.keys, newKeyState(key))
	}
	h.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			rs := pr.In.Context().Value(ctxKey{}).(*reqState)
			pr.SetURL(cfg.UpstreamURL)
			pr.Out.Header.Set("Authorization", "Bearer "+rs.ks.key.Token)
			pr.Out.Header.Del("X-HTTP-Method-Override")
		},
		ModifyResponse: func(resp *http.Response) error {
			rs := resp.Request.Context().Value(ctxKey{}).(*reqState)
			rs.status = resp.StatusCode
			h.record(rs)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			rs := r.Context().Value(ctxKey{}).(*reqState)
			rs.status = 0
			h.record(rs)
			if errors.Is(err, context.DeadlineExceeded) {
				writeError(w, http.StatusGatewayTimeout, "upstream_timeout", "the upstream did not answer in time")
				return
			}
			writeError(w, http.StatusBadGateway, "upstream_error", "the upstream request failed")
		},
		ErrorLog: nil,
	}
	return h
}

// Register adds the health check and the proxy handler to a gin engine.
func (h *Handler) Register(r *gin.Engine) {
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.NoRoute(h.Handle)
}

func writeError(w http.ResponseWriter, status int, id, message string) {
	body, _ := json.Marshal(map[string]string{"id": id, "message": "digitalocean-proxy: " + message})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func rejectionID(status int) string {
	if status == http.StatusForbidden {
		return "forbidden"
	}
	return "unprocessable_entity"
}

// authenticate finds the key a request's bearer token belongs to. Every key
// is compared, in constant time.
func (h *Handler) authenticate(r *http.Request) *keyState {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return nil
	}
	sent := sha256.Sum256([]byte(token))
	var found *keyState
	for _, ks := range h.keys {
		want := sha256.Sum256([]byte(ks.key.KeyValue))
		if subtle.ConstantTimeCompare(sent[:], want[:]) == 1 {
			found = ks
		}
	}
	return found
}

func (h *Handler) logDecision(rs *reqState) {
	h.Log.Info().
		Str("key", rs.keyName).
		Str("method", rs.method).
		Str("path", rs.path).
		Str("decision", rs.decision).
		Str("reason", rs.reason).
		Int("upstream_status", rs.status).
		Msg("decision")
}

// record applies the request's effect once the upstream outcome is known.
func (h *Handler) record(rs *reqState) {
	if rs.effect == nil || rs.recorded {
		return
	}
	rs.recorded = true
	rs.ks.record(rs.effect, rs.status, rs.snapshots, h.Now(), h.cfg.PendingTimeout)
}

// Handle is the gin handler for every path but the health check.
func (h *Handler) Handle(c *gin.Context) {
	req := c.Request
	rs := &reqState{method: req.Method, path: req.URL.Path, decision: decisionReject}
	// Deferred before anything is forwarded, so the line is still written
	// when the client has gone and ServeHTTP panics.
	defer h.logDecision(rs)

	reject := func(status int, id, reason string) {
		rs.reason = reason
		writeError(c.Writer, status, id, reason)
	}

	ks := h.authenticate(req)
	if ks == nil {
		reject(http.StatusUnauthorized, "unauthorized", "unknown key")
		return
	}
	rs.ks, rs.keyName = ks, ks.key.Name
	key := ks.key

	rawURI, _, _ := strings.Cut(req.RequestURI, "?")
	if !policy.PathFormOK(req.URL.Path, req.URL.RawPath) || strings.Contains(rawURI, "%") {
		reject(http.StatusForbidden, "forbidden", "malformed path")
		return
	}

	body, err := io.ReadAll(io.LimitReader(req.Body, MaxBody+1))
	if err != nil {
		reject(http.StatusBadRequest, "bad_request", "the request body could not be read")
		return
	}
	if len(body) > MaxBody {
		reject(http.StatusRequestEntityTooLarge, "request_too_large", "the request body is over 1 MB")
		return
	}

	preq, rej := policy.Prepare(h.cfg, key, req.Method, req.URL.Path, req.Header.Get("Content-Type"), body)
	if rej != nil {
		if key.Audit {
			rs.decision, rs.reason = decisionWouldReject, rej.Reason
			h.forward(c, rs, body, true, false)
			return
		}
		reject(rej.Status, rejectionID(rej.Status), rej.Reason)
		return
	}

	encoded := preq.EncodedBody()
	if encoded == nil {
		encoded = body
	}
	keepQuery := req.Method == http.MethodGet
	needs := preq.Needs()
	if !needs.Any() {
		rs.decision, rs.effect = decisionAllow, preq.Effect(nil)
		h.forward(c, rs, encoded, keepQuery, false)
		return
	}

	ks.requests.Lock()
	defer ks.requests.Unlock()
	detached := req.Method != http.MethodGet

	lookupCtx, cancel := context.WithTimeout(req.Context(), h.LookupTimeout)
	st, err := h.gather(lookupCtx, ks, needs)
	cancel()
	if err != nil {
		if req.Context().Err() != nil {
			reject(http.StatusBadGateway, "client_gone", "client_gone")
			return
		}
		h.Log.Warn().Str("key", key.Name).Err(err).Msg("lookup failed")
		if key.Audit {
			rs.decision, rs.reason, rs.effect = decisionWouldReject, "lookup_failed", preq.Effect(nil)
			h.forward(c, rs, body, true, detached)
			return
		}
		reject(http.StatusBadGateway, "lookup_failed", "lookup_failed")
		return
	}
	if count, ok := st.Counts[policy.CountDropletSnapshots]; ok {
		rs.snapshots = &count
	}

	if rej := preq.Decide(st); rej != nil {
		if key.Audit {
			rs.decision, rs.reason, rs.effect = decisionWouldReject, rej.Reason, preq.Effect(st)
			h.forward(c, rs, body, true, detached)
			return
		}
		reject(rej.Status, rejectionID(rej.Status), rej.Reason)
		return
	}

	rs.decision, rs.effect = decisionAllow, preq.Effect(st)
	h.forward(c, rs, encoded, keepQuery, detached)
}

// forward sends the request upstream with body as its body. A detached
// request keeps going when the client disconnects.
func (h *Handler) forward(c *gin.Context, rs *reqState, body []byte, keepQuery, detached bool) {
	ctx := c.Request.Context()
	if detached {
		// WithoutCancel alone has a nil Done channel, which makes
		// ReverseProxy fall back to CloseNotifier; the timeout gives it one.
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, h.ProxyTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, ctxKey{}, rs)

	out := c.Request.Clone(ctx)
	out.Body = io.NopCloser(bytes.NewReader(body))
	out.ContentLength = int64(len(body))
	out.TransferEncoding = nil
	out.Header.Del("Transfer-Encoding")
	if len(body) > 0 {
		out.Header.Set("Content-Length", strconv.Itoa(len(body)))
	} else {
		out.Body = http.NoBody
		out.Header.Del("Content-Length")
	}
	if !keepQuery {
		out.URL.RawQuery = ""
	}
	h.proxy.ServeHTTP(c.Writer, out)
}

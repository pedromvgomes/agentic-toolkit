package collector

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// maxBody bounds a request body after gzip decoding.
const maxBody = 4 << 20

// IdentityName is the daemon value GET /v1/identity reports, which tells a
// client that the process on the port is the Collector.
const IdentityName = "agtk-collector"

// ResolveFunc resolves a working directory to a Project and repo. It has the
// shape of usageidentity.ResolveIdentity.
type ResolveFunc func(ctx context.Context, cwd string, lookup usageidentity.LookupEnv) usageidentity.Identity

// Options configures a Server.
type Options struct {
	// Sender delivers rows to the ingest endpoint. The Server never reads the
	// ingest token or sets a credential itself. Batches are staged bound to
	// Sender.Destination, and a flush sends only the batches bound to it, so
	// no batch is sent with another destination's credential.
	Sender *usageingest.Sender
	// Store holds the registered sessions and the Outbox. Its bound,
	// usage.outbox_max_bytes, decides whether a row is held or sent at once.
	Store *usagestate.Store
	// Resolve resolves a registration's working directory. Nil is
	// usageidentity.ResolveIdentity.
	Resolve ResolveFunc
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
	// AgtkVersion is stamped on every row and reported by GET /v1/identity.
	AgtkVersion string
	// RequestTimeout bounds reading a request's header and body and sending
	// the rows of a request the Outbox does not hold. It bounds resolving an
	// identity too, which also never takes longer than resolveTimeout. Zero is
	// no bound.
	RequestTimeout time.Duration
}

// Server is the Collector's loopback HTTP receiver.
type Server struct {
	sender  *usageingest.Sender
	store   *usagestate.Store
	resolve ResolveFunc
	now     func() time.Time
	version string
	timeout time.Duration
	http    *http.Server

	// registering is held to write a registration, in the session table and in
	// children, and to read both for an export, so that neither sees half of the
	// other. It is taken before the Store's lock, children.mu and labels.mu, and
	// is never held over a send.
	registering sync.RWMutex
	// labels places each row in the prompt and skill its work belongs to.
	labels *labels
	// children stamps the rows of sessions started from another one.
	children *children
	// after calls f in its own goroutine once d has passed. It is the timer a
	// child settles on, and runs on for a child settled before then.
	after func(d time.Duration, f func())
	// abandonAfter is how long Shutdown waits for settlements it cancelled.
	abandonAfter time.Duration
	// settlePause is the time between two attempts to stage settled rows.
	settlePause time.Duration
	// settleCtx is cancelled when a Shutdown's context ends, ending any send
	// of settled rows in flight.
	settleCtx    context.Context
	stopSettling context.CancelFunc
	// dest is the Sender's destination; store stages batches bound to it.
	dest string
	// interval is the time between two flushes nothing triggered.
	interval time.Duration
	// kick triggers a flush. It holds one value, so triggers that arrive
	// while a flush runs coalesce into the next one.
	kick chan struct{}
	// flushCtx is cancelled by Shutdown, ending the flush loop and any send
	// a flush has in flight.
	flushCtx    context.Context
	stopFlush   context.CancelFunc
	flushDone   chan struct{}
	mu          sync.Mutex
	loopStarted bool
	stopped     bool
}

// New returns a Server over opts. Call Serve to start it.
func New(opts Options) *Server {
	s := &Server{
		sender:       opts.Sender,
		store:        opts.Store.WithDestination(opts.Sender.Destination()),
		resolve:      opts.Resolve,
		now:          opts.Now,
		version:      opts.AgtkVersion,
		timeout:      opts.RequestTimeout,
		dest:         opts.Sender.Destination(),
		labels:       newLabels(),
		children:     newChildren(),
		after:        func(d time.Duration, f func()) { time.AfterFunc(d, f) },
		abandonAfter: abandonAfter,
		settlePause:  settlePause,
		interval:     flushInterval,
		kick:         make(chan struct{}, 1),
		flushDone:    make(chan struct{}),
	}
	s.flushCtx, s.stopFlush = context.WithCancel(context.Background())
	s.settleCtx, s.stopSettling = context.WithCancel(context.Background())
	if s.resolve == nil {
		s.resolve = usageidentity.ResolveIdentity
	}
	if s.now == nil {
		s.now = time.Now
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/logs", s.handleLogs)
	mux.HandleFunc("POST /v1/sessions", s.handleSessions)
	mux.HandleFunc("POST /v1/prompts", s.handlePrompts)
	mux.HandleFunc("GET /v1/identity", s.handleIdentity)
	s.http = &http.Server{Handler: loopbackHostOnly(mux), ReadHeaderTimeout: opts.RequestTimeout, ReadTimeout: opts.RequestTimeout}
	return s
}

// loopbackHostOnly refuses, before any route runs, a request whose Host is not
// a loopback name. A web page whose hostname was DNS-rebound to 127.0.0.1
// reaches the daemon same-origin and can POST application/json without a CORS
// preflight; its Host is the attacker's name, which no local client sends.
func loopbackHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		} else {
			host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		}
		if !usagetoken.IsLoopback(host) {
			http.Error(w, "Host must be a loopback address", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Listen listens on the loopback interface at port.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// Serve serves on l until Shutdown and returns nil after a Shutdown. It
// refuses a listener that is not bound to a loopback address. The first Serve
// starts the flush loop, which flushes at once and then on every trigger and
// interval.
func (s *Server) Serve(l net.Listener) error {
	if a, ok := l.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
		return fmt.Errorf("collector: %s is not a loopback address", l.Addr())
	}
	s.mu.Lock()
	if !s.loopStarted && !s.stopped {
		s.loopStarted = true
		s.kickFlush()
		go s.flushLoop()
	}
	s.mu.Unlock()
	if err := s.http.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown stops accepting connections and waits for the requests in flight,
// the sends they make included, then settles every waiting child and forwards
// their rows, then stops the flush loop, cancelling the send of a flush in
// flight, and waits for it to end. It returns early with ctx's error when ctx
// ends first; the children's rows not forwarded by then are staged in the
// Outbox, and counted lost when it does not take them. A cancelled flush keeps
// its batches and stamps no failure.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if serr := s.settleAll(ctx); err == nil {
		err = serr
	}
	s.mu.Lock()
	s.stopped = true
	started := s.loopStarted
	s.mu.Unlock()
	s.stopFlush()
	if !started {
		return err
	}
	select {
	case <-s.flushDone:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stats describes the state directory the Server writes to.
func (s *Server) Stats() (usagestate.Stats, error) {
	return s.store.Stats()
}

func (s *Server) handleIdentity(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Daemon      string `json:"daemon"`
		AgtkVersion string `json:"agtk_version"`
		PID         int    `json:"pid"`
		KeyID       string `json:"key_id"`
		Destination string `json:"destination"`
	}{IdentityName, s.version, os.Getpid(), s.sender.KeyID(), s.dest})
}

// readBody returns the request's JSON body, gzip decoded, writing the error
// response itself when it cannot: 415 for another media type, 413 for a body
// over maxBody once decoded, 400 for a body that cannot be read.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return nil, false
	}
	var src io.Reader = http.MaxBytesReader(w, r.Body, limit)
	switch r.Header.Get("Content-Encoding") {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(src)
		if err != nil {
			http.Error(w, "invalid gzip body", http.StatusBadRequest)
			return nil, false
		}
		defer zr.Close()
		src = zr
	default:
		http.Error(w, "unsupported Content-Encoding", http.StatusUnsupportedMediaType)
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(src, limit+1))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge) || int64(len(body)) > limit:
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return nil, false
	case err != nil:
		http.Error(w, "unreadable body", http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// handleLogs parses an OTLP logs export and forwards the rows of its
// registered sessions, each under the prompt and skill its work belongs to.
// API requests of a session nobody registered are dropped and counted, as are
// the records parseLogs ignores; observations of such a session are discarded
// uncounted. The rows of a child that has not settled are kept and answered 200.
// The exporter is answered 503 when forward could not take the other rows.
//
// The exporter hanging up does not cancel the send: ingest may store a row whose
// request was abandoned, and a send cut short would count it lost.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r, maxBody)
	if !ok {
		return
	}
	events, observations, ignored, err := parseLogs(body)
	if err != nil {
		http.Error(w, "malformed OTLP body", http.StatusBadRequest)
		return
	}
	delta := usagestate.Counters{IgnoredEvents: int64(ignored)}
	var ids []string
	asked := map[string]bool{}
	ask := func(id string) {
		if !asked[id] {
			asked[id] = true
			ids = append(ids, id)
		}
	}
	for _, e := range events {
		ask(e.sessionID)
	}
	for _, o := range observations {
		ask(o.sessionID)
	}
	rows, err := s.placeExport(ids, events, observations, &delta)
	if err != nil {
		http.Error(w, "session table unreadable", http.StatusInternalServerError)
		return
	}
	status, _ := s.forward(context.WithoutCancel(r.Context()), rows, &delta)
	s.count(delta)
	if status != http.StatusOK {
		http.Error(w, "rows not forwarded", status)
	}
}

// placeExport records what an export says of its registered sessions, those
// among ids, and returns the rows of its events that are to be forwarded now. It
// adds the events of other sessions to delta. No registration takes effect while
// it runs, so a row is mapped and placed under the same one.
func (s *Server) placeExport(ids []string, events []apiRequest, observations []observation, delta *usagestate.Counters) ([]usagerow.Row, error) {
	s.registering.RLock()
	defer s.registering.RUnlock()
	now := s.now()
	seen, err := s.store.SeeSessions(ids, now)
	if err != nil {
		return nil, err
	}
	var known []observation
	for _, o := range observations {
		if _, ok := seen[o.sessionID]; ok {
			known = append(known, o)
		}
	}
	for _, e := range events {
		if _, ok := seen[e.sessionID]; ok {
			known = append(known, observation{kind: apiRequestEvent, sessionID: e.sessionID, promptID: e.promptID, timestamp: e.began, sequence: e.sequence, agentID: e.agentID, parentAgentID: e.parentAgentID})
		}
	}
	// Everything the export says is recorded before any row of it is mapped:
	// the records of an export are in no order.
	s.labels.record(known, now)
	var rows []usagerow.Row
	for _, e := range events {
		sess, ok := seen[e.sessionID]
		if !ok {
			delta.UnregisteredDrops++
			continue
		}
		reg := registration{
			project:               optional(sess.Project),
			repo:                  optional(sess.Repo),
			parentSessionID:       optional(sess.ParentSessionID),
			monitoringEnvironment: sess.MonitoringEnvironment,
		}
		rows = append(rows, s.attribute(e).row(reg, s.version))
	}
	return s.children.place(rows, seen, now), nil
}

// attribute returns e with the prompt and skill its work belongs to, as of when
// the request began: a skill activated while it ran may be one it chose. Its
// timestamp is left as it is.
func (s *Server) attribute(e apiRequest) apiRequest {
	promptID, skill := s.labels.origin(e.sessionID, work{promptID: e.promptID, agentID: e.agentID, at: e.began})
	e.promptID = promptID
	// A skill the event names is the harness's own and is never replaced.
	if e.skill == "" {
		e.skill = skill
	}
	return e
}

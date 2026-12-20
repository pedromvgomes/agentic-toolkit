package collector

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usageidentity"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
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
	// ingest token or sets a credential itself.
	Sender *usageingest.Sender
	// Store holds the registered sessions and the Outbox. Its bound,
	// usage.outbox_max_bytes, decides whether a row is held or sent at once.
	Store *usagestate.Store
	// Destination is the destination the Sender's token names, as
	// usagetoken.Token.Destination gives it. Batches are staged bound to it,
	// and a flush sends only the batches bound to it.
	Destination string
	// Resolve resolves a registration's working directory. Nil is
	// usageidentity.ResolveIdentity.
	Resolve ResolveFunc
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
	// AgtkVersion is stamped on every row and reported by GET /v1/identity.
	AgtkVersion string
	// RequestTimeout bounds reading a request's header, resolving an
	// identity and sending the rows of a request the Outbox does not hold.
	// Zero is no bound.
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

	// dest is Options.Destination; store stages batches bound to it.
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
		sender:    opts.Sender,
		store:     opts.Store.WithDestination(opts.Destination),
		resolve:   opts.Resolve,
		now:       opts.Now,
		version:   opts.AgtkVersion,
		timeout:   opts.RequestTimeout,
		dest:      opts.Destination,
		interval:  flushInterval,
		kick:      make(chan struct{}, 1),
		flushDone: make(chan struct{}),
	}
	s.flushCtx, s.stopFlush = context.WithCancel(context.Background())
	if s.resolve == nil {
		s.resolve = usageidentity.ResolveIdentity
	}
	if s.now == nil {
		s.now = time.Now
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/logs", s.handleLogs)
	mux.HandleFunc("POST /v1/sessions", s.handleSessions)
	mux.HandleFunc("GET /v1/identity", s.handleIdentity)
	s.http = &http.Server{Handler: loopbackHostOnly(mux), ReadHeaderTimeout: opts.RequestTimeout}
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
		if !loopbackHost(host) {
			http.Error(w, "Host must be a loopback address", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackHost reports whether host is localhost, an IPv4 address in
// 127.0.0.0/8, or ::1. A name that only starts like one, such as
// 127.0.0.1.example.com, is not, and neither is an IPv4-mapped IPv6 address.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if strings.Contains(host, ":") {
		return ip.Equal(net.IPv6loopback)
	}
	return ip.IsLoopback()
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
// the sends they make included, then stops the flush loop, cancelling the
// send of a flush in flight, and waits for it to end. It returns early with
// ctx's error when ctx ends first. A cancelled flush keeps its batches and
// stamps no failure.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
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
	_, _ = fmt.Fprintf(w, `{"daemon":%q,"agtk_version":%q}`, IdentityName, s.version)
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
// registered sessions. Events of a session nobody registered are dropped and
// counted, as are the records that are not API requests. The exporter is
// answered 503 when forward could not take the rows.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r, maxBody)
	if !ok {
		return
	}
	events, ignored, err := parseLogs(body)
	if err != nil {
		http.Error(w, "malformed OTLP body", http.StatusBadRequest)
		return
	}
	delta := usagestate.Counters{IgnoredEvents: int64(ignored)}
	regs := map[string]*registration{}
	var rows []usagerow.Row
	for _, e := range events {
		reg, seen := regs[e.sessionID]
		if !seen {
			reg, err = s.lookup(e.sessionID)
			if err != nil {
				http.Error(w, "session table unreadable", http.StatusInternalServerError)
				return
			}
			regs[e.sessionID] = reg
		}
		if reg == nil {
			delta.UnregisteredDrops++
			continue
		}
		rows = append(rows, e.row(*reg, s.version))
	}
	status := s.forward(r.Context(), rows, &delta)
	s.count(delta)
	if status != http.StatusOK {
		http.Error(w, "rows not forwarded", status)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// lookup reads a session's registration and refreshes its last-seen time. A
// session nobody registered gives nil.
func (s *Server) lookup(id string) (*registration, error) {
	sess, ok, err := s.store.GetSession(id)
	if err != nil || !ok {
		return nil, err
	}
	if _, err := s.store.TouchSession(id, s.now()); err != nil {
		return nil, err
	}
	return &registration{
		project:               optional(sess.Project),
		repo:                  optional(sess.Repo),
		parentSessionID:       optional(sess.ParentSessionID),
		monitoringEnvironment: sess.MonitoringEnvironment,
	}, nil
}

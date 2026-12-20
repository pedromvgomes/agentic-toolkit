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
	// Store holds the registered sessions and the Outbox.
	Store *usagestate.Store
	// Resolve resolves a registration's working directory. Nil is
	// usageidentity.ResolveIdentity.
	Resolve ResolveFunc
	// Now is the clock. Nil is time.Now.
	Now func() time.Time
	// AgtkVersion is stamped on every row and reported by GET /v1/identity.
	AgtkVersion string
	// RequestTimeout bounds reading a request's header and resolving an
	// identity. Zero is no bound.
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

	// deliver receives the rows of one /v1/logs request that belong to
	// registered sessions. Nil drops them.
	deliver func(ctx context.Context, rows []usagerow.Row)
}

// New returns a Server over opts. Call Serve to start it.
func New(opts Options) *Server {
	s := &Server{
		sender:  opts.Sender,
		store:   opts.Store,
		resolve: opts.Resolve,
		now:     opts.Now,
		version: opts.AgtkVersion,
		timeout: opts.RequestTimeout,
	}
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
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: opts.RequestTimeout}
	return s
}

// Listen listens on the loopback interface at port.
func Listen(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// Serve serves on l until Shutdown and returns nil after a Shutdown. It
// refuses a listener that is not bound to a loopback address.
func (s *Server) Serve(l net.Listener) error {
	if a, ok := l.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
		return fmt.Errorf("collector: %s is not a loopback address", l.Addr())
	}
	if err := s.http.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown stops accepting connections and waits for the requests in flight,
// or for ctx to end.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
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

// handleLogs parses an OTLP logs export and hands the rows of its registered
// sessions to deliver. Events of a session nobody registered are dropped.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r, maxBody)
	if !ok {
		return
	}
	events, _, err := parseLogs(body)
	if err != nil {
		http.Error(w, "malformed OTLP body", http.StatusBadRequest)
		return
	}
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
		if reg != nil {
			rows = append(rows, e.row(*reg, s.version))
		}
	}
	if s.deliver != nil && len(rows) > 0 {
		s.deliver(r.Context(), rows)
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

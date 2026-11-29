package dashapitest

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Server is a fake Dash on a real httptest listener.
type Server struct {
	URL string // http://127.0.0.1:<port>

	fake *fake
}

// NewServer starts a fake Dash serving h. It stops when the test ends.
func NewServer(t testing.TB, h Handlers) *Server {
	t.Helper()
	f := newFake(t, h)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rep := f.receive(Request{
			Method:   r.Method,
			Path:     r.URL.Path,
			RawQuery: r.URL.RawQuery,
			Port:     localPort(r),
		}, r.Host)
		if rep.block {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", rep.contentType)
		w.WriteHeader(rep.status)
		_, _ = w.Write(rep.body)
	}))
	t.Cleanup(func() {
		// Closing the connections first ends the context of a request held
		// by Block, so Close does not wait on it.
		srv.CloseClientConnections()
		srv.Close()
	})
	return &Server{URL: srv.URL, fake: f}
}

// Requests returns the requests received so far, in order.
func (s *Server) Requests() []Request {
	return s.fake.recorded()
}

// localPort is the port of the listener that took r.
func localPort(r *http.Request) int {
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
		return addr.Port
	}
	return 0
}

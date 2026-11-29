package dashapitest

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"syscall"
	"testing"
)

// Transport is a fake Dash in memory: an http.RoundTripper that answers
// without a socket. It starts no goroutines, so it works inside a synctest
// bubble; build it there.
type Transport struct {
	fake *fake

	mu    sync.Mutex
	ports map[int]bool // the ports that answer; nil before SetPort: all do
}

var _ http.RoundTripper = (*Transport)(nil)

// NewTransport returns a fake Dash serving h in memory. Every port answers
// until SetPort is called.
func NewTransport(t testing.TB, h Handlers) *Transport {
	t.Helper()
	return &Transport{fake: newFake(t, h)}
}

// SetPort makes only ports answer, replacing any earlier set, as when Dash
// relaunches on a new port. With no ports nothing answers: Dash is down. A
// request to another port fails as a refused dial and is not recorded.
func (tr *Transport) SetPort(ports ...int) {
	open := make(map[int]bool, len(ports))
	for _, p := range ports {
		open[p] = true
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.ports = open
}

func (tr *Transport) answers(port int) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.ports == nil || tr.ports[port]
}

// Requests returns the requests received so far, in order.
func (tr *Transport) Requests() []Request {
	return tr.fake.recorded()
}

// RoundTrip answers req from the handlers. A Block handler waits for the
// request context and returns its error. A request whose context is already
// done fails with the context's error and is not recorded, as a real
// transport fails it before dialing.
func (tr *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(req.URL.Port())
	if err != nil {
		return nil, fmt.Errorf("dashapitest: bad port in %s: %w", req.URL.Redacted(), err)
	}
	if !tr.answers(port) {
		return nil, refused(req.URL.Hostname(), port)
	}

	rep := tr.fake.receive(Request{
		Method:   req.Method,
		Path:     req.URL.Path,
		RawQuery: req.URL.RawQuery,
		Port:     port,
	}, req.URL.Host)
	if rep.block {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return &http.Response{
		Status:        fmt.Sprintf("%d %s", rep.status, http.StatusText(rep.status)),
		StatusCode:    rep.status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {rep.contentType}},
		Body:          io.NopCloser(bytes.NewReader(rep.body)),
		ContentLength: int64(len(rep.body)),
		Request:       req,
	}, nil
}

// refused is the error a dial to a closed local port returns.
func refused(host string, port int) error {
	err := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	if ip := net.ParseIP(host); ip != nil {
		err.Addr = &net.TCPAddr{IP: ip, Port: port}
	}
	return err
}

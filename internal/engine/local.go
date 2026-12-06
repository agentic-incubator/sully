package engine

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// errNotLocal marks a connection or redirect that local-only stopped.
var errNotLocal = errors.New("local-only: the address is not this computer")

// client returns the HTTP client for this engine. With LocalOnly on it is a client that cannot leave
// this computer even if the server it talks to tries to send it elsewhere.
func (a API) client() *http.Client {
	switch {
	case a.LocalOnly && a.HTTP == nil:
		return loopbackClient
	case a.LocalOnly:
		c := *a.HTTP
		c.CheckRedirect = localRedirectsOnly
		return &c
	case a.HTTP != nil:
		return a.HTTP
	}
	return plainClient
}

// plainClient has no overall timeout: a local model can take minutes to write. The caller's context
// decides when to give up.
var plainClient = &http.Client{}

// loopbackClient is the second lock behind API.allowed. It uses no proxy, refuses a redirect to any
// other computer (a redirect would repeat the request, text included, at the new address) and refuses
// to open a connection to an address that is not loopback, checked after the name is looked up.
var loopbackClient = &http.Client{
	CheckRedirect: localRedirectsOnly,
	Transport: &http.Transport{
		Proxy:           nil,
		DialContext:     loopbackDialer.DialContext,
		MaxIdleConns:    4,
		IdleConnTimeout: 90 * time.Second,
	},
}

var loopbackDialer = &net.Dialer{Timeout: 30 * time.Second, Control: loopbackOnly}

func localRedirectsOnly(req *http.Request, _ []*http.Request) error {
	if !config.IsLocalURL(req.URL.String()) {
		return fmt.Errorf("%w (a redirect to %s)", errNotLocal, req.URL.Host)
	}
	return nil
}

// loopbackOnly runs just before a connection is opened, with the numeric address it would go to.
func loopbackOnly(_, address string, _ syscall.RawConn) error {
	if !config.IsLoopbackAddress(address) {
		return fmt.Errorf("%w (%s)", errNotLocal, address)
	}
	return nil
}

// IsLoopbackAddress reports whether a numeric "host:port" address, as a dialer has it just before it
// opens a connection, is on this computer. The rule is config.IsLoopbackAddress, beside
// config.IsLocalURL; this name stays for the callers that already have it.
func IsLoopbackAddress(address string) bool { return config.IsLoopbackAddress(address) }

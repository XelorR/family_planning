package rtsync

import (
	"familyplanner/internal/i18n"

	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Connection errors are translation keys.
var (
	ErrPin   = errors.New(i18n.N("The server certificate does not match the fingerprint in the code"))
	ErrToken = errors.New(i18n.N("The server rejected the access token"))
	ErrSpace = errors.New(i18n.N("The server rejected the family key"))
	ErrFull  = errors.New(i18n.N("The server refused to store more data"))
)

// PinOf is the fingerprint for a code: base64url(SHA-256(SubjectPublicKeyInfo)).
func PinOf(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return b64(sum[:])
}

func newHTTPClient(pin string) *http.Client {
	tc := &tls.Config{MinVersion: tls.VersionTLS13}
	if pin != "" {
		// Self-hosted server with a self-signed certificate: trust exactly the key from the code.
		// System certificate authorities are not involved, and the host name does not matter.
		tc.InsecureSkipVerify = true
		tc.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || PinOf(cs.PeerCertificates[0]) != pin {
				return ErrPin
			}
			return nil
		}
	}
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           d.DialContext,
		TLSClientConfig:       tc,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
	}}
}

func (e *Engine) endpoint(path string) string {
	return e.opt.Code.URL + "/v1/s/" + e.k.space + path
}

func (e *Engine) auth(r *http.Request) {
	r.Header.Set("Authorization", "Bearer "+e.opt.Code.Token)
	r.Header.Set("X-FP-Space-Key", e.k.auth)
}

func statusErr(code int) error {
	switch code {
	case http.StatusUnauthorized:
		return ErrToken
	case http.StatusForbidden:
		return ErrSpace
	case http.StatusInsufficientStorage, http.StatusRequestEntityTooLarge:
		return ErrFull
	}
	return fmt.Errorf("HTTP %d", code)
}

func fatal(err error) bool {
	return errors.Is(err, ErrPin) || errors.Is(err, ErrToken) || errors.Is(err, ErrSpace)
}

// netLoop keeps the stream of edits from the server and sends our own; on disconnect it
// retries with a growing pause (up to a minute). Access errors are retried too, but less often.
func (e *Engine) netLoop() {
	defer e.wg.Done()
	backoff := time.Second
	for {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-e.stop:
			case <-ctx.Done():
			}
			cancel()
		}()
		ready := make(chan struct{})
		sendErr := make(chan error, 1)
		go func() {
			select {
			case <-ready:
				sendErr <- e.sendLoop(ctx)
				cancel()
			case <-ctx.Done():
			}
		}()
		err := e.stream(ctx, ready)
		cancel()
		select {
		case se := <-sendErr:
			if se != nil && !errors.Is(se, context.Canceled) {
				err = se
			}
		default:
		}
		select {
		case <-e.stop:
			e.setStatus(StateStopped, "")
			return
		default:
		}
		wait := backoff
		select {
		case <-ready:
			wait = time.Second
		default:
		}
		switch {
		case fatal(err):
			e.setStatus(StateError, err.Error())
			wait = time.Minute
		case err != nil:
			e.setStatus(StateOffline, err.Error())
		}
		select {
		case <-e.stop:
			e.setStatus(StateStopped, "")
			return
		case <-time.After(wait):
		}
		select {
		case <-ready: // the connection worked for a while, so retry immediately
			backoff = time.Second
		default:
			if backoff < time.Minute {
				backoff *= 2
			}
		}
	}
}

// stream reads SSE: "id: N / data: base64" is a batch, "event: ready" means the log has caught up.
func (e *Engine) stream(ctx context.Context, ready chan struct{}) error {
	e.mu.Lock()
	after := e.m.LastSeq
	e.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.endpoint("/stream?after="+strconv.FormatUint(after, 10)), nil)
	if err != nil {
		return err
	}
	e.auth(req)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := e.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrPin) || strings.Contains(err.Error(), ErrPin.Error()) {
			return ErrPin
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusErr(resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	var id uint64
	var data, event string
	readyOnce := false
	// The server sends a comment every 20 s; silence for more than a minute means the connection is dead.
	alive := time.AfterFunc(time.Minute, func() { resp.Body.Close() })
	defer alive.Stop()
	for sc.Scan() {
		alive.Reset(time.Minute)
		line := sc.Text()
		switch {
		case line == "":
			switch {
			case event == "ready":
				if !readyOnce {
					readyOnce = true
					close(ready)
					e.setStatus(StateOnline, "")
					go e.scan()
				} else {
					e.setStatus(StateOnline, "")
				}
			case data != "":
				if blob, err := base64.StdEncoding.DecodeString(data); err == nil {
					e.receive(id, blob)
				}
			}
			id, data, event = 0, "", ""
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "id: "):
			id, _ = strconv.ParseUint(line[4:], 10, 64)
		case strings.HasPrefix(line, "data: "):
			data += line[6:]
		case strings.HasPrefix(line, "event: "):
			event = line[7:]
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return io.ErrUnexpectedEOF
}

const maxBatch = 400

// sendLoop sends the edit queue in batches; an error drops the connection.
func (e *Engine) sendLoop(ctx context.Context) error {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		for {
			e.mu.Lock()
			n := min(len(e.m.Outbox), maxBatch)
			ops := append([]Op(nil), e.m.Outbox[:n]...)
			node := e.m.Node
			e.mu.Unlock()
			if n == 0 {
				break
			}
			blob, err := e.k.seal(batch{N: node, Ops: ops})
			if err != nil {
				return err
			}
			if err := e.post(ctx, blob); err != nil {
				return err
			}
			e.mu.Lock()
			e.m.Outbox = e.m.Outbox[n:]
			if len(e.m.Outbox) == 0 {
				e.m.Outbox = nil
			}
			e.metaDirty = true
			e.status.Synced = time.Now()
			e.mu.Unlock()
			e.opt.OnChange()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.wake:
		case <-t.C:
		}
	}
}

func (e *Engine) post(ctx context.Context, blob []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint("/ops"), bytes.NewReader(blob))
	if err != nil {
		return err
	}
	e.auth(req)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusErr(resp.StatusCode)
	}
	return nil
}

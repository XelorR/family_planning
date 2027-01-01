// fpsync-server is the real-time sync server for Family Planner.
//
//	fpsync-server [-listen :8443] [-data ./fpsync-data] [-host name]... [-url https://host:8443]
//	fpsync-server code      print the connection code and exit
//	fpsync-server version
//
// Without -cert/-key the server creates a self-signed certificate (ECDSA P-256) and
// prints its fingerprint: devices trust exactly this key, not certificate
// authorities. With -cert/-key (e.g. from Let's Encrypt) the fingerprint is printed too;
// it can be removed from the code, and devices then verify the certificate the usual way.
// -plain-http is only for use behind a TLS reverse proxy (Caddy, nginx) on the same machine.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"familyplanner/internal/rtsync"
	"familyplanner/internal/rtsync/server"
)

var version = "dev"

type hosts []string

func (h *hosts) String() string     { return strings.Join(*h, ",") }
func (h *hosts) Set(v string) error { *h = append(*h, v); return nil }

func main() {
	var (
		listen    = flag.String("listen", ":8443", "address to listen on")
		dataDir   = flag.String("data", "fpsync-data", "data directory (token, certificate, family logs)")
		certFile  = flag.String("cert", "", "TLS certificate (PEM); empty — self-signed in the data directory")
		keyFile   = flag.String("key", "", "TLS private key (PEM)")
		publicURL = flag.String("url", "", "address devices use, e.g. https://planner.example.org:8443")
		plain     = flag.Bool("plain-http", false, "no TLS: only behind a TLS reverse proxy on the same machine")
		maxSpaces = flag.Int("max-families", 20, "how many families may be created on this server")
		maxMB     = flag.Int64("max-family-mb", 256, "log size limit per family, MB")
		names     hosts
	)
	flag.Var(&names, "host", "host name or IP for the self-signed certificate (repeatable)")
	flag.Parse()
	cmd := flag.Arg(0)
	if cmd == "version" {
		fmt.Println(version)
		return
	}
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	token, err := loadToken(filepath.Join(*dataDir, "token"))
	if err != nil {
		log.Fatal(err)
	}
	var cert tls.Certificate
	if !*plain {
		if *certFile != "" || *keyFile != "" {
			cert, err = tls.LoadX509KeyPair(*certFile, *keyFile)
		} else {
			cert, err = selfSigned(*dataDir, names)
		}
		if err != nil {
			log.Fatal(err)
		}
	}
	code := rtsync.Code{URL: codeURL(*publicURL, *listen, names), Token: token}
	if !*plain {
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			log.Fatal(err)
		}
		code.Pin = rtsync.PinOf(leaf)
	}
	printCode(code, *plain)
	if cmd == "code" {
		return
	}
	if cmd != "" {
		log.Fatalf("unknown command %q (use: code, version)", cmd)
	}

	srv, err := server.New(server.Config{Dir: *dataDir, Token: token, MaxSpaces: *maxSpaces, MaxSpaceBytes: *maxMB << 20})
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()
	hs := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	if !*plain {
		hs.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	} else if h, _, _ := net.SplitHostPort(*listen); h == "" || h == "0.0.0.0" || h == "::" {
		log.Printf("WARNING: -plain-http listens on all interfaces; use -listen 127.0.0.1:PORT behind the proxy")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hs.Shutdown(sctx)
	}()
	log.Printf("fpsync-server %s listening on %s", version, *listen)
	if *plain {
		err = hs.ListenAndServe()
	} else {
		err = hs.ListenAndServeTLS("", "")
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func loadToken(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(b[:])
	return t, os.WriteFile(path, []byte(t+"\n"), 0o600)
}

// selfSigned loads or creates a certificate in the data folder. The key fingerprint
// stays the same as long as the files are kept; otherwise the codes on devices must be updated.
func selfSigned(dir string, names []string) (tls.Certificate, error) {
	cp, kp := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if c, err := tls.LoadX509KeyPair(cp, kp); err == nil {
		return c, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Family Planner sync server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(20, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if h, err := os.Hostname(); err == nil {
		tpl.DNSNames = append(tpl.DNSNames, h)
	}
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(kp, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(cp, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return tls.Certificate{}, err
	}
	return tls.LoadX509KeyPair(cp, kp)
}

func codeURL(public, listen string, names []string) string {
	if public != "" {
		return strings.TrimRight(public, "/")
	}
	host := "SERVER-ADDRESS"
	if len(names) > 0 {
		host = names[0]
	} else if h, err := os.Hostname(); err == nil {
		host = h
	}
	_, port, _ := net.SplitHostPort(listen)
	if port == "" || port == "443" {
		return "https://" + host
	}
	return "https://" + net.JoinHostPort(host, port)
}

func printCode(c rtsync.Code, plain bool) {
	fmt.Println()
	fmt.Println("Server code for the first device (Settings → Real-time sync → paste → Create family):")
	fmt.Println()
	fmt.Println("  " + c.String())
	fmt.Println()
	if c.Pin != "" {
		fmt.Println("Certificate fingerprint (SHA-256 of the public key): " + c.Pin)
	}
	if plain {
		fmt.Println("TLS is terminated by your reverse proxy: devices check its certificate as usual.")
	}
	if strings.Contains(c.URL, "SERVER-ADDRESS") {
		fmt.Println("Replace SERVER-ADDRESS with the address devices use, or start with -url https://host:port")
	}
	fmt.Println("Keep the code private: it contains the server access token.")
	fmt.Println()
}

package web

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"mcity/game"
	"mcity/rules"
	"mcity/store"
)

// app holds what the request handlers share. The save is only touched inside store.Batch.
type app struct {
	cfg     Config
	store   *store.Store
	rules   *rules.Rules
	game    *game.Service
	client  *clientStatic // nil without a built client
	patched sync.Map      // rules file name -> patched XML
	started time.Time
}

// Server is a started server.
type Server struct {
	HTTPPort  int
	HTTPSPort int // 0 when embedded

	servers []*http.Server
	store   *store.Store
}

// Start opens the save, binds the listeners (127.0.0.1 only) and serves in the background.
func Start(cfg Config) (_ *Server, err error) {
	if cfg.Embedded {
		cfg.DisableFacebookShim, cfg.RequireFacebookShim = true, false
	}
	if cfg.RequireFacebookShim && cfg.DisableFacebookShim {
		return nil, errors.New("the required HTTPS Facebook shim is disabled")
	}
	if cfg.ClientDist == "" {
		cfg.ClientDist = filepath.Join(cfg.WorkspaceRoot, "apps", "client", "dist")
	}
	r := rules.Load(rules.DataDir(cfg.WorkspaceRoot))
	st, err := store.Open(cfg.DBPath, r)
	if err != nil {
		return nil, err
	}
	var listeners []net.Listener
	defer func() {
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			st.Close()
		}
	}()

	a := &app{cfg: cfg, store: st, rules: r, game: game.New(st, r, game.Options{UpgradesPerDay: cfg.UpgradesPerDay}), started: time.Now()}
	// Creates or repairs the save before the first request.
	if err := a.withUser(func(store.User) error { return nil }); err != nil {
		return nil, fmt.Errorf("prepare the save %s: %w", cfg.DBPath, err)
	}
	if isFile(filepath.Join(cfg.ClientDist, "index.html")) {
		a.client = &clientStatic{root: cfg.ClientDist}
	}
	if _, err := os.Stat(cfg.mcityDir()); err != nil {
		log.Printf("[mcity] Game assets are missing: %v", err)
	}

	var tlsConfig *tls.Config
	if !cfg.Embedded {
		cert, err := selfSigned()
		if err != nil {
			return nil, err
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}}
	}

	listen := func(port int) (net.Listener, int, error) {
		l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			return nil, 0, err
		}
		listeners = append(listeners, l)
		return l, l.Addr().(*net.TCPAddr).Port, nil
	}

	var facebook net.Listener
	var facebookPort int
	if !cfg.DisableFacebookShim {
		var fbErr error
		if facebook, facebookPort, fbErr = listen(cfg.FacebookPort); fbErr != nil {
			if cfg.RequireFacebookShim {
				return nil, fmt.Errorf("HTTPS Facebook shim on port %d: %w", cfg.FacebookPort, fbErr)
			}
			log.Printf("[mcity] Failed to start HTTPS Facebook shim on port %d: %v", cfg.FacebookPort, fbErr)
		}
	}
	s := &Server{store: st}
	plain, port, err := listen(cfg.HTTPPort)
	if err != nil {
		return nil, fmt.Errorf("HTTP listen on %d: %w", cfg.HTTPPort, err)
	}
	s.HTTPPort = port
	var secure net.Listener
	if !cfg.Embedded {
		if secure, s.HTTPSPort, err = listen(cfg.HTTPSPort); err != nil {
			return nil, fmt.Errorf("HTTPS listen on %d: %w", cfg.HTTPSPort, err)
		}
	}
	a.cfg.HTTPPort, a.cfg.HTTPSPort = s.HTTPPort, s.HTTPSPort

	serve := func(srv *http.Server, l net.Listener) {
		go func() {
			if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("[mcity] Server on %s stopped: %v", l.Addr(), err)
			}
		}()
	}
	newServer := func(h http.Handler) *http.Server {
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second}
		s.servers = append(s.servers, srv)
		return srv
	}
	site := newServer(a)
	serve(site, plain)
	log.Printf("[mcity] HTTP server listening at http://127.0.0.1:%d", s.HTTPPort)
	if secure != nil {
		serve(site, tls.NewListener(secure, tlsConfig))
		log.Printf("[mcity] HTTPS server listening at https://127.0.0.1:%d", s.HTTPSPort)
		log.Printf("[mcity] Launcher available at https://127.0.0.1:%d/launcher", s.HTTPSPort)
	}
	if facebook != nil {
		serve(newServer(http.HandlerFunc(a.facebook)), tls.NewListener(facebook, tlsConfig))
		log.Printf("[mcity] HTTPS Facebook shim listening at https://127.0.0.1:%d", facebookPort)
	}
	return s, nil
}

// Stop lets running requests finish (2 s at most) and closes the save.
func (s *Server) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, srv := range s.servers {
		wg.Go(func() {
			if srv.Shutdown(ctx) != nil {
				srv.Close()
			}
		})
	}
	wg.Wait()
	if err := s.store.Close(); err != nil {
		log.Printf("[mcity] Closing the save failed: %v", err)
	}
}

// withUser runs fn in one save transaction.
func (a *app) withUser(fn func(user store.User) error) error {
	return a.store.Batch(func() error {
		user, err := a.store.EnsureUser()
		if err != nil {
			return err
		}
		return fn(user)
	})
}

// selfSigned makes the certificate of both HTTPS listeners. The lifetime stays below Apple's 398-day limit.
func selfSigned() (tls.Certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "localhost", Organization: []string{"Millionaire City Revival"}},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(0, 0, 365),
		DNSNames:              []string{"localhost", "graph.facebook.com", "api.facebook.com"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// Disposable TLS termination for the browser suite, using Go's built-in
// httptest certificate. Both sockets are numeric loopback, on ephemeral ports.
package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func main() {
	port, err := strconv.ParseUint(os.Args[1], 10, 16)
	if err != nil || port == 0 {
		log.Fatal("expected a loopback port")
	}
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.FormatUint(port, 10)}
	edge := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		// Traefik v3 forwards TLS WebSocket upgrades as wss. ReverseProxy
		// has already restored the negotiated Upgrade on the outgoing request.
		proto := "https"
		if strings.EqualFold(r.Out.Header.Get("Upgrade"), "websocket") {
			proto = "wss"
			if len(os.Args) == 3 && os.Args[2] == "basic-console" {
				// Model a server with no scope subprotocol. Keep the real
				// browser handshake, ticket admission and game dispatcher.
				r.Out.Header.Del("Sec-WebSocket-Protocol")
			}
		}
		r.Out.Header.Set("X-Forwarded-Proto", proto)
		// A single simulated admitted client. Never take this value from the request.
		r.Out.Header.Set("X-Real-IP", "10.23.45.67")
	}})
	defer edge.Close()
	hash := sha256.Sum256(edge.Certificate().RawSubjectPublicKeyInfo)
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{"url": edge.URL, "spki": base64.StdEncoding.EncodeToString(hash[:])}); err != nil {
		log.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

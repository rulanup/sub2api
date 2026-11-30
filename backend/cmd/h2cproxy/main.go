package main

import (
	"context"
	"crypto/tls"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

// h2c reverse proxy: stands in for envoy/traefik in front of the gateway.
// nginx cannot do this (it only speaks HTTP/1.1 upstream), which is exactly the
// deployment trap this test is meant to surface.
func main() {
	listen := os.Args[1]
	target := os.Args[2]

	upstream, err := url.Parse(target)
	if err != nil {
		log.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	// Flush immediately: the gateway streams frames, and a buffering proxy
	// would collapse the stream into one delayed blob.
	proxy.FlushInterval = -1
	proxy.Transport = &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		},
	}

	log.Printf("h2c proxy %s -> %s", listen, target)
	server := &http.Server{
		Addr:    listen,
		Handler: h2c.NewHandler(proxy, &http2.Server{}),
	}
	log.Fatal(server.ListenAndServe())
}

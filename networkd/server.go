// Package networkd serves ARAM's virtual handset and shared game rankings.
package networkd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"time"

	authd "github.com/mirusu400/aram-authd"
)

// New opens the ranking database and creates a handler for one virtual network.
func New(database, defaultNumber string) (http.Handler, error) {
	profile, err := authd.NewGrant(defaultNumber)
	if err != nil {
		return nil, err
	}
	rankings, err := openRankingServer(database)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/v1/handset" {
			rankings.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		if len(r.URL.RawQuery) > 80 {
			http.Error(w, "handset query too long", http.StatusBadRequest)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || (len(query) != 0 && (len(query) != 1 || len(query["number"]) != 1)) {
			http.Error(w, "invalid handset query", http.StatusBadRequest)
			return
		}
		handset := profile
		if query.Has("number") {
			handset, err = authd.NewGrant(query.Get("number"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
		_, _ = io.WriteString(w, handset.SubscriberNumber())
	}), nil
}

// Run is shared by aram-networkd and the original aram-rankd command.
func Run(args []string) error {
	flags := flag.NewFlagSet("aram-networkd", flag.ContinueOnError)
	listen := flags.String("listen", "127.0.0.1:17840", "virtual network listen address")
	db := flags.String("db", "aram-rankings.json", "ranking database file")
	number := flags.String("number", authd.DefaultSubscriberNumber, "default virtual handset number")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	handler, err := New(*db, *number)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	log.Printf("serving ARAM virtual network on %s", listener.Addr())
	return server.Serve(listener)
}

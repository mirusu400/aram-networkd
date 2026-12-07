// Package server hosts ARAM's virtual handset network.
package server

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/mirusu400/aram-networkd"
	"github.com/mirusu400/aram-networkd/internal/filelock"
	"github.com/mirusu400/aram-networkd/protocol"
)

// New opens the shared services for one virtual handset network.
func New(database, defaultNumber string) (http.Handler, error) {
	if filelock.Supported {
		return NewShared(database, defaultNumber)
	}
	profile, err := networkd.NewGrant(defaultNumber)
	if err != nil {
		return nil, err
	}
	rankings, err := openRankingServer(database)
	if err != nil {
		return nil, err
	}
	sms, err := openSMSStore(database + ".sms.json")
	if err != nil {
		return nil, err
	}
	koin, err := openKOINStore(database + ".koin.json")
	if err != nil {
		return nil, err
	}
	janggi, err := openJanggiStore(database + ".janggi.json")
	if err != nil {
		return nil, err
	}
	hero, err := openHeroStore(database + ".hero.json")
	if err != nil {
		return nil, err
	}
	nurse, err := openNurseStore(database + ".nurse.json")
	if err != nil {
		return nil, err
	}
	return handler(profile, rankings, sms, koin, janggi, hero, nurse), nil
}

func handler(profile networkd.Grant, rankings, sms, koin, janggi, hero, nurse http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/v1/sms/send", "/v1/sms/peek", "/v1/sms/ack":
			sms.ServeHTTP(w, r)
			return
		case "/v1/carrier":
			serveCarrier(w, r)
			return
		case "/v1/socket":
			if len(r.URL.RawQuery) > 256 {
				http.Error(w, "socket query too long", http.StatusBadRequest)
				return
			}
			q := r.URL.Query()
			port, _ := strconv.ParseUint(q.Get("port"), 10, 16)
			switch protocol.SocketEndpoint(q.Get("host"), uint16(port)) {
			case protocol.NurseGifts:
				nurse.ServeHTTP(w, r)
			case protocol.HeroService:
				hero.ServeHTTP(w, r)
			case protocol.KartRanking, protocol.KafraRanking, protocol.ThiefRanking:
				rankings.ServeHTTP(w, r)
			case "janggi":
				janggi.ServeHTTP(w, r)
			default:
				if r.Header.Get("X-Aram-Handset") != "" {
					koin.ServeHTTP(w, r)
				} else {
					serveSocket(w, r, nil, nil)
				}
			}
			return
		case "/v1/handset":
		default:
			if len(r.RequestURI) > 8192 {
				http.Error(w, "URI too long", http.StatusRequestURITooLong)
				return
			}
			if _, ok := rankingURL(r); !ok {
				http.NotFound(w, r)
				return
			}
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
			handset, err = networkd.NewGrant(query.Get("number"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
		_, _ = io.WriteString(w, handset.SubscriberNumber())
	})
}

// Run is shared by aram-networkd and the original aram-rankd command.
func Run(args []string) error {
	flags := flag.NewFlagSet("aram-networkd", flag.ContinueOnError)
	listen := flags.String("listen", "127.0.0.1:17840", "virtual network listen address")
	db := flags.String("db", "aram-rankings.json", "ranking database file")
	number := flags.String("number", networkd.DefaultSubscriberNumber, "default virtual handset number")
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

// D4RKSIDE's addition to cargadgetd_app_maps (MIT): the map's navigator is
// d4rkside-mapsd (D4RKSIDE-Linux's apps/maps/mapsd), not Pure Maps. Registered under the
// "puremaps" id too, after nav.go's init (this file sorts last), so the
// app's default reaches it with no setting changed.

package nav

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func init() {
	Register("d4rkside", openD4)
	Register("puremaps", openD4)
	GlyphDirs = append([]string{"/usr/share/d4rkside-maps/navigation"}, GlyphDirs...)
}

func d4Sock() string {
	if p := os.Getenv("D4RKSIDE_MAPS_SOCK"); p != "" {
		return p
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	return filepath.Join(run, "d4rkside-maps.sock")
}

type d4Trip struct {
	State          string       `json:"state"`
	HasRoute       bool         `json:"hasRoute"`
	Running        bool         `json:"running"`
	AlongRoute     bool         `json:"alongRoute"`
	Icon           string       `json:"icon"`
	ManDist        string       `json:"manDist"`
	ManTime        string       `json:"manTime"`
	Street         string       `json:"street"`
	Narrative      string       `json:"narrative"`
	DestDist       string       `json:"destDist"`
	DestTime       string       `json:"destTime"`
	DestEta        string       `json:"destEta"`
	Progress       int          `json:"progress"`
	RoundaboutExit int          `json:"roundaboutExit"`
	Route          [][2]float64 `json:"route"`
	RouteStamp     int          `json:"routeStamp"`
}

type d4Source struct {
	mu    sync.Mutex
	trip  Trip
	route []Point
	stamp int
	http  *http.Client
	once  sync.Once
	stop  chan struct{}
	done  chan struct{}
}

func openD4() Source {
	s := &d4Source{
		trip:  Trip{Err: "maps service not running"},
		stamp: -1,
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
		http: &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", d4Sock())
			}}},
	}
	go s.loop()
	return s
}

func (s *d4Source) get(withRoute bool) (d4Trip, error) {
	u := "http://maps/trip"
	if withRoute {
		u += "?route=1"
	}
	var t d4Trip
	resp, err := s.http.Get(u)
	if err != nil {
		return t, err
	}
	defer resp.Body.Close()
	return t, json.NewDecoder(resp.Body).Decode(&t)
}

func (s *d4Source) poll() {
	t, err := s.get(false)
	if err != nil {
		s.mu.Lock()
		s.trip, s.route = Trip{Err: "maps service not running"}, nil
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	stale := t.RouteStamp != s.stamp
	s.mu.Unlock()
	var pts []Point
	if stale && t.HasRoute {
		if full, err := s.get(true); err == nil {
			t = full
			for _, p := range full.Route {
				pts = append(pts, Point{Lat: p[0], Lon: p[1]})
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trip = Trip{
		OK: true, HasRoute: t.HasRoute, Running: t.Running, AlongRoute: t.AlongRoute,
		Icon: t.Icon, ManDist: t.ManDist, ManTime: t.ManTime, Street: t.Street, Narrative: t.Narrative,
		DestDist: t.DestDist, DestTime: t.DestTime, DestEta: t.DestEta, Progress: t.Progress,
		RoundaboutExit: t.RoundaboutExit,
	}
	if !t.HasRoute {
		s.route, s.stamp = nil, t.RouteStamp
	} else if stale && pts != nil {
		s.route, s.stamp = pts, t.RouteStamp
	}
}

func (s *d4Source) loop() {
	defer close(s.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.poll()
		select {
		case <-s.stop:
			return
		case <-tick.C:
		}
	}
}

func (s *d4Source) Snapshot() Trip {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.trip
}

func (s *d4Source) Route() []Point {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.route
}

func (s *d4Source) Close() {
	s.once.Do(func() { close(s.stop) })
	<-s.done
}

// Package autovpn detects ТСПУ-stalled direct sites and routes them via VLESS
// using sing-box clash_api snapshots, active probes and hot-reloaded rule-sets.
package autovpn

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type ConnSnapshot struct {
	ID       string   `json:"id"`
	Upload   int64    `json:"upload"`
	Download int64    `json:"download"`
	Start    string   `json:"start"`
	Chains   []string `json:"chains"`
	Rule     string   `json:"rule"`
	Metadata struct {
		Network         string `json:"network"`
		Inbound         string `json:"type"`
		SourceIP        string `json:"sourceIP"`
		DestinationIP   string `json:"destinationIP"`
		DestinationPort string `json:"destinationPort"`
		Host            string `json:"host"`
	} `json:"metadata"`
}

type Snapshot struct {
	Connections map[string]ConnSnapshot
}

type Client struct {
	addr   string
	secret string
	http   *http.Client
}

func NewClient(addr, secret string) *Client {
	return &Client{
		addr:   addr,
		secret: secret,
		http:   &http.Client{Timeout: 2 * time.Second},
	}
}

func (c *Client) Fetch(ctx context.Context) (Snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+c.addr+"/connections", nil)
	if err != nil {
		return Snapshot{}, fmt.Errorf("build request: %w", err)
	}
	if c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Snapshot{}, fmt.Errorf("fetch connections: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Snapshot{}, fmt.Errorf("fetch connections: status %d", resp.StatusCode)
	}
	var raw struct {
		Connections []ConnSnapshot `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return Snapshot{}, fmt.Errorf("decode connections: %w", err)
	}
	snap := Snapshot{Connections: make(map[string]ConnSnapshot, len(raw.Connections))}
	for _, conn := range raw.Connections {
		snap.Connections[conn.ID] = conn
	}
	return snap, nil
}

type EventKind string

const (
	EventOpened  EventKind = "opened"
	EventUpdated EventKind = "updated"
	EventClosed  EventKind = "closed"
)

type Event struct {
	Kind      EventKind
	Conn      ConnSnapshot
	DownDelta int64
	Lifetime  time.Duration
}

// Diff turns two snapshots into opened/closed events; closed events carry the
// connection lifetime and its final download counter.
func Diff(prev, cur map[string]ConnSnapshot, now time.Time) []Event {
	events := make([]Event, 0, 8)
	for id, conn := range cur {
		if _, ok := prev[id]; !ok {
			events = append(events, Event{Kind: EventOpened, Conn: conn})
			continue
		}
		if before := prev[id]; conn.Download != before.Download {
			events = append(events, Event{Kind: EventUpdated, Conn: conn, DownDelta: conn.Download - before.Download})
		}
	}
	for id, conn := range prev {
		if _, ok := cur[id]; ok {
			continue
		}
		lifetime := time.Duration(0)
		if start, err := time.Parse(time.RFC3339Nano, conn.Start); err == nil {
			lifetime = now.Sub(start)
		}
		events = append(events, Event{Kind: EventClosed, Conn: conn, Lifetime: lifetime})
	}
	return events
}

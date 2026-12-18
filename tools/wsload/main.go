// Command wsload opens N WebSocket clients against a running core, each
// subscribed to all states, for a while (G-22, bench/scale). Client 0 also
// sends a toggle every 2 s and times its acknowledgement. It prints a JSON
// summary and exits non-zero if a client got an error or resync_required.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type summary struct {
	Clients   int       `json:"clients"`
	Messages  []int     `json:"messages"`
	Problems  []string  `json:"problems"`
	Commands  int       `json:"commands"`
	CommandMS []float64 `json:"-"`
	P95MS     float64   `json:"command_ack_p95_ms"`
}

func main() {
	url := flag.String("url", "ws://127.0.0.1:8080/api/v1/ws", "WebSocket URL")
	clients := flag.Int("clients", 5, "clients")
	duration := flag.Duration("duration", time.Minute, "how long to run")
	entity := flag.String("entity", "", "entity client 0 toggles every 2 s; empty: none")
	token := flag.String("token", "", "API token the clients log in with")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	sum := summary{Clients: *clients, Messages: make([]int, *clients), Problems: []string{}}
	var mu sync.Mutex
	problem := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		sum.Problems = append(sum.Problems, fmt.Sprintf(format, args...))
	}
	var wg sync.WaitGroup
	for i := range *clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, _, err := websocket.Dial(ctx, *url, nil)
			if err != nil {
				problem("client %d: %v", i, err)
				return
			}
			defer func() { _ = conn.CloseNow() }()
			conn.SetReadLimit(16 << 20)
			if *token != "" {
				if err := wsjson.Write(ctx, conn, map[string]any{"id": 1, "type": "auth", "token": *token}); err != nil {
					problem("client %d: %v", i, err)
					return
				}
			}
			if err := wsjson.Write(ctx, conn, map[string]any{"id": 2, "type": "subscribe_states"}); err != nil {
				problem("client %d: %v", i, err)
				return
			}
			sent := map[int64]time.Time{}
			var smu sync.Mutex
			if i == 0 && *entity != "" {
				go func() {
					tick := time.NewTicker(2 * time.Second)
					defer tick.Stop()
					for id := int64(100); ; id++ {
						select {
						case <-ctx.Done():
							return
						case <-tick.C:
						}
						smu.Lock()
						sent[id] = time.Now()
						smu.Unlock()
						_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "command", "entity": *entity, "command": "toggle"})
					}
				}()
			}
			for {
				var m struct {
					ID   int64  `json:"id"`
					Type string `json:"type"`
					OK   *bool  `json:"ok"`
				}
				if err := wsjson.Read(ctx, conn, &m); err != nil {
					if ctx.Err() == nil {
						problem("client %d: %v", i, err)
					}
					return
				}
				mu.Lock()
				sum.Messages[i]++
				mu.Unlock()
				switch {
				case m.Type == "resync_required":
					problem("client %d: resync_required", i)
				case m.Type == "result" && m.OK != nil && !*m.OK:
					problem("client %d: request %d failed", i, m.ID)
				case m.Type == "result" && m.ID >= 100:
					smu.Lock()
					if at, ok := sent[m.ID]; ok {
						mu.Lock()
						sum.Commands++
						sum.CommandMS = append(sum.CommandMS, float64(time.Since(at).Microseconds())/1000)
						mu.Unlock()
					}
					smu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if n := len(sum.CommandMS); n > 0 {
		slices.Sort(sum.CommandMS)
		sum.P95MS = sum.CommandMS[(n*95+99)/100-1]
	}
	_ = json.NewEncoder(os.Stdout).Encode(sum)
	if len(sum.Problems) > 0 {
		os.Exit(1)
	}
}

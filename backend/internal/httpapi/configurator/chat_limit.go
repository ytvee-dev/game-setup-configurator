package configurator

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// A single pilot backend owns the ledger in the persistent PocketBase volume.
type chatQuota struct {
	mu                 sync.Mutex
	file               string
	minute, day, total int
}

type usage struct {
	Day      string
	Calls    int
	Sessions map[string]int
	Minute   int64
	Recent   map[string]int
}

func limit(name string, fallback int) int {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n < 1 || n > 1000000 {
		return fallback
	}
	return n
}

func newQuota(dir string) *chatQuota {
	return &chatQuota{file: filepath.Join(dir, "chat-usage.json"), minute: limit("CHAT_PER_MINUTE", 10), day: limit("CHAT_PER_DAY", 200), total: limit("CHAT_PROVIDER_PER_DAY", 1000)}
}

func counterKey(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// Reserve one provider call and one message together. This adapter does no retries.
func (q *chatQuota) reserve(now time.Time, session, ip string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var u usage
	data, err := os.ReadFile(q.file)
	if err == nil {
		if err = json.Unmarshal(data, &u); err != nil {
			return 0, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	local := now.In(time.FixedZone("KZ", 5*3600))
	day := local.Format("2006-01-02")
	if u.Day != day {
		u = usage{Day: day, Sessions: map[string]int{}}
	}
	minute := now.Unix() / 60
	if u.Minute != minute || u.Recent == nil {
		u.Recent = map[string]int{}
		u.Minute = minute
	}
	if u.Sessions == nil {
		return 0, errors.New("invalid usage ledger")
	}
	sid, addr := counterKey("session:"+session), counterKey("ip:"+ip)
	if u.Calls >= q.total || u.Sessions[sid] >= q.day {
		return 86400 - local.Hour()*3600 - local.Minute()*60 - local.Second(), nil
	}
	if u.Recent[sid] >= q.minute || u.Recent[addr] >= 5*q.minute {
		return 60 - local.Second(), nil
	}
	u.Recent[sid]++
	u.Recent[addr]++
	u.Calls++
	u.Sessions[sid]++
	data, err = json.Marshal(u)
	if err != nil {
		return 0, err
	}
	if err = os.WriteFile(q.file+".tmp", data, 0600); err != nil {
		return 0, err
	}
	return 0, os.Rename(q.file+".tmp", q.file)
}

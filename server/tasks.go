package main

import (
	"sync"
	"time"
)

// task 是一次异步缓存下载任务。
type task struct {
	mu       sync.Mutex
	id       string
	state    string // running / done / error
	received int64
	total    int64
	errMsg   string
	created  time.Time
}

// taskJSON 是 GET /api/cache/task 的响应体（契约字段）。
type taskJSON struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Error    string `json:"error"`
}

func (t *task) snapshot() taskJSON {
	t.mu.Lock()
	defer t.mu.Unlock()
	return taskJSON{ID: t.id, State: t.state, Received: t.received, Total: t.total, Error: t.errMsg}
}

func (t *task) setTotal(total int64) {
	t.mu.Lock()
	t.total = total
	t.mu.Unlock()
}

func (t *task) progress(received, total int64) {
	t.mu.Lock()
	t.received = received
	if total > 0 {
		t.total = total
	}
	t.mu.Unlock()
}

func (t *task) finish(errMsg string) {
	t.mu.Lock()
	if errMsg == "" {
		t.state = "done"
		t.errMsg = ""
	} else {
		t.state = "error"
		t.errMsg = errMsg
	}
	t.mu.Unlock()
}

// taskTable 保存任务表，ID 形如 t1、t2……
type taskTable struct {
	mu sync.Mutex
	n  int
	m  map[string]*task
}

func newTaskTable() *taskTable {
	return &taskTable{m: make(map[string]*task)}
}

func (tt *taskTable) newTask() *task {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	tt.n++
	id := "t" + itoa(tt.n)
	t := &task{id: id, state: "running", created: time.Now()}
	tt.m[id] = t
	return t
}

func (tt *taskTable) get(id string) (*task, bool) {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	t, ok := tt.m[id]
	return t, ok
}

// itoa 避免为了一个数字引入 strconv 的字符串拼装开销（也方便测试）。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

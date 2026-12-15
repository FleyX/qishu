// Package journal 只在 Helper 内按条件读取系统日志，不复用任务详情的脱敏通道。
package journal

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Filter struct {
	Text    string `json:"text"`
	Level   string `json:"level"`
	Service string `json:"service"`
	Since   int64  `json:"since"`
	Until   int64  `json:"until"`
}
type Entry struct {
	At      time.Time `json:"at"`
	Source  string    `json:"source"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}
type Result struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
}

var service = regexp.MustCompile(`^[a-zA-Z0-9_@:.\\-]+\.service$`)

func (f Filter) Valid() bool {
	const maxTime = 253402300799999
	return utf8.ValidString(f.Text) && utf8.RuneCountInString(f.Text) <= 256 &&
		(f.Level == "" || len(f.Level) == 1 && f.Level >= "0" && f.Level <= "7") &&
		(f.Service == "" || len(f.Service) <= 255 && service.MatchString(f.Service)) &&
		f.Since >= 0 && f.Since <= maxTime && (f.Until == 0 || f.Until >= f.Since && f.Until <= maxTime)
}

// 不把全文条件交给命令行，避免泄露给进程清单或解释为正则。
func Read(ctx context.Context, f Filter) (Result, error) {
	if !f.Valid() {
		return Result{}, errors.New("invalid filter")
	}
	args := []string{"--no-pager", "--reverse", "--all", "--output=json", "--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT,SYSLOG_IDENTIFIER,_COMM"}
	if f.Since != 0 {
		args = append(args, fmt.Sprintf("--since=@%d.%03d", f.Since/1000, f.Since%1000))
	}
	if f.Until != 0 {
		args = append(args, fmt.Sprintf("--until=@%d.%03d999", f.Until/1000, f.Until%1000))
	}
	if f.Level != "" {
		args = append(args, "--priority="+f.Level+".."+f.Level)
	}
	if f.Service != "" {
		args = append(args, "_SYSTEMD_UNIT="+f.Service)
	}
	child, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(child, "/usr/bin/journalctl", args...)
	cmd.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0"}
	var warning warningFlag
	cmd.Stderr = &warning
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err = cmd.Start(); err != nil {
		return Result{}, err
	}
	out, limited, err := scan(pipe, f)
	if limited || err != nil {
		stop()
	}
	wait := cmd.Wait()
	if err != nil || ctx.Err() != nil || (!limited && wait != nil) {
		return Result{}, errors.New("journal read failed")
	}
	if warning && len(out.Entries) == 0 {
		return Result{}, nil
	}
	out.Truncated = out.Truncated || bool(warning)
	return out, nil
}

type warningFlag bool

func (w *warningFlag) Write(p []byte) (int, error) { *w = true; return len(p), nil }

type row struct {
	Stamp      string          `json:"__REALTIME_TIMESTAMP"`
	Unit       string          `json:"_SYSTEMD_UNIT"`
	Identifier string          `json:"SYSLOG_IDENTIFIER"`
	Command    string          `json:"_COMM"`
	Priority   string          `json:"PRIORITY"`
	Message    json.RawMessage `json:"MESSAGE"`
}

func scan(r io.Reader, f Filter) (Result, bool, error) {
	out := Result{Entries: []Entry{}}
	const maxScan = 8 << 20
	input := &io.LimitedReader{R: r, N: maxScan + 1}
	lines := bufio.NewReaderSize(input, 512<<10)
	remaining := 900 << 10
	for {
		line, err := lines.ReadSlice('\n')
		if err == bufio.ErrBufferFull || input.N == 0 {
			out.Truncated = true
			return out, true, nil
		}
		if err == io.EOF && len(line) == 0 {
			return out, false, nil
		}
		if err != nil {
			return Result{}, false, io.ErrUnexpectedEOF
		}
		var v row
		if !utf8.Valid(line) || json.Unmarshal(line, &v) != nil {
			return Result{}, false, errors.New("invalid journal entry")
		}
		us, err := strconv.ParseInt(v.Stamp, 10, 64)
		if err != nil || us < 0 || us/1000 > 253402300799999 {
			return Result{}, false, errors.New("invalid journal time")
		}
		if us/1000 < f.Since || f.Until != 0 && us/1000 > f.Until || f.Service != "" && v.Unit != f.Service || f.Level != "" && v.Priority != f.Level {
			continue
		}
		var message string
		if len(v.Message) == 0 || string(v.Message) == "null" {
			out.Truncated = true
			continue
		}
		if v.Message[0] == '[' {
			var b []byte
			if json.Unmarshal(v.Message, &b) != nil || !utf8.Valid(b) {
				out.Truncated = true
				continue
			}
			message = string(b)
		} else if json.Unmarshal(v.Message, &message) != nil {
			out.Truncated = true
			continue
		}
		if !strings.Contains(message, f.Text) {
			continue
		}
		source := v.Unit
		if source == "" {
			source = v.Identifier
		}
		if source == "" {
			source = v.Command
		}
		e := Entry{time.UnixMicro(us).UTC(), source, v.Priority, message}
		data, err := json.Marshal(e)
		if err != nil {
			return Result{}, false, err
		}
		remaining -= len(data) + 1
		if len(out.Entries) >= 200 || remaining < 0 {
			out.Truncated = true
			return out, true, nil
		}
		out.Entries = append(out.Entries, e)
	}
}

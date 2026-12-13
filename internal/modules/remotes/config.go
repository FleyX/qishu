package remotes

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Request struct {
	Plan
	AuthorizedTarget string `json:"authorizedTarget,omitempty"`
	Action           string `json:"action"`
	Name             string `json:"name"`
	Provider         string `json:"provider"`
	Endpoint         string `json:"endpoint"`
	User             string `json:"user"`
	Region           string `json:"region"`
	DriveID          string `json:"driveId"`
	DriveType        string `json:"driveType"`
	Secret           string `json:"secret"`
	Version          string `json:"version"`
	Ticket           string `json:"ticket"`
	Confirmed        bool   `json:"confirmed"`
	AllowWake        bool   `json:"allowWake"`
}

var namePattern = regexp.MustCompile(`^[A-Za-z][a-zA-Z0-9_-]{1,63}$`)
var externalType = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var externalName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,127}$`)
var accessSecret = regexp.MustCompile(`^[A-Za-z0-9_+./=-]{1,256}$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var idPattern = regexp.MustCompile(`^[a-zA-Z0-9._!-]{1,256}$`)

func clean(s string) bool {
	return s != "" && len(s) <= 16384 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
}
func (q Request) Valid() bool {
	if q.Action == "list" {
		return q == (Request{Action: "list"})
	}
	if !namePattern.MatchString(q.Name) || q.Confirmed != (q.Ticket != "") || (q.Confirmed && !digest.MatchString(q.Ticket)) {
		return false
	}
	if q.Action == "transfer" {
		return q.validPlan()
	}
	if q.Plan != (Plan{}) || q.AuthorizedTarget != "" || q.AllowWake != (q.Action == "test" && q.Confirmed) {
		return false
	}
	if q.Action == "create" {
		if q.Version != "" {
			return false
		}
	} else if !digest.MatchString(q.Version) {
		return false
	}
	switch q.Action {
	case "test", "unlink":
		return q.Provider+q.Endpoint+q.User+q.Region+q.DriveID+q.DriveType+q.Secret == ""
	case "create", "update":
	default:
		return false
	}
	if !clean(q.Secret) {
		return false
	}
	if q.Provider == "drive" || q.Provider == "onedrive" {
		var token struct {
			Access  string    `json:"access_token"`
			Refresh string    `json:"refresh_token"`
			Type    string    `json:"token_type"`
			Expiry  time.Time `json:"expiry"`
		}
		if q.User+q.Region+q.Endpoint != "" || json.Unmarshal([]byte(q.Secret), &token, json.RejectUnknownMembers(true)) != nil || !clean(token.Access) || !clean(token.Refresh) || !strings.EqualFold(token.Type, "Bearer") || !token.Expiry.After(time.Now()) {
			return false
		}
		if q.Provider == "drive" {
			return q.DriveID+q.DriveType == ""
		}
		return idPattern.MatchString(q.DriveID) && (q.DriveType == "business" || q.DriveType == "personal" || q.DriveType == "documentLibrary")
	}
	if !clean(q.User) || !clean(q.Endpoint) || q.DriveID+q.DriveType != "" {
		return false
	}
	if q.Provider == "sftp" {
		host, port, e := net.SplitHostPort(q.Endpoint)
		n, err := strconv.ParseUint(port, 10, 16)
		return e == nil && err == nil && n > 0 && (idPattern.MatchString(host) || net.ParseIP(host) != nil) && q.Region == ""
	}
	u, e := url.Parse(q.Endpoint)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return q.Provider == "webdav" && q.Region == "" || q.Provider == "s3" && idPattern.MatchString(q.Region) && idPattern.MatchString(q.User) && accessSecret.MatchString(q.Secret)
}

func command(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "/usr/bin/rclone", args...)
	c.Env = []string{"HOME=/nonexistent", "LANG=C"}
	return c
}
func render(ctx context.Context, q Request) (string, bool) {
	head := fmt.Sprintf("[%s]\ntype = %s\n", q.Name, q.Provider)
	switch q.Provider {
	case "s3":
		return head + fmt.Sprintf("provider = Other\nendpoint = %s\nregion = %s\naccess_key_id = %s\nsecret_access_key = %s\n", q.Endpoint, q.Region, q.User, q.Secret), true
	case "onedrive":
		head += fmt.Sprintf("drive_id = %s\ndrive_type = %s\n", q.DriveID, q.DriveType)
		fallthrough
	case "drive":
		return head + "token = " + q.Secret + "\n", true
	}
	c := command(ctx, "obscure", "-")
	c.Stdin = strings.NewReader(q.Secret + "\n")
	var out bytes.Buffer
	c.Stdout = &out
	if c.Run() != nil || !clean(strings.TrimSuffix(out.String(), "\n")) {
		return "", false
	}
	head += fmt.Sprintf("user = %s\npass = %s\n", q.User, strings.TrimSuffix(out.String(), "\n"))
	if q.Provider == "webdav" {
		return head + "url = " + q.Endpoint + "\nvendor = other\n", true
	}
	host, port, _ := net.SplitHostPort(q.Endpoint)
	return head + fmt.Sprintf("host = %s\nport = %s\nknown_hosts_file = /etc/ssh/ssh_known_hosts\nshell_type = none\ndisable_hashcheck = true\n", host, port), true
}

// 只向子进程传递当前连接的副本，避免测试刷新凭据或写回原配置。
func probe(ctx context.Context, name, config string) bool {
	f, e := os.CreateTemp("/run", ".qishu-probe-")
	if e != nil {
		return false
	}
	defer f.Close()
	if os.Remove(f.Name()) != nil {
		return false
	}
	if _, e = f.WriteString(config); e != nil {
		return false
	}
	c := command(ctx, "lsf", "--config", "/proc/self/fd/3", "--max-depth", "1", "--retries", "1", "--low-level-retries", "1", "--ask-password=false", name+":")
	c.ExtraFiles = []*os.File{f}
	return c.Run() == nil
}

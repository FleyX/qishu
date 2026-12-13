package tasks

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/netip"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

//go:embed credential.py
var credentialBody string

type Credential struct {
	Operation   string `json:"operation"`
	Name        string `json:"name"`
	Address     string `json:"address,omitempty"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user,omitempty"`
	HostKey     string `json:"hostKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Direction   string `json:"direction,omitempty"`
	Dataset     string `json:"dataset,omitempty"`
}

var peerUser = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,30}$`)

func (q Request) IsCredential() bool {
	return q.Credential != nil || q.Action == "previewCredential" || q.Action == "applyCredential"
}

func (q Request) ValidCredential() bool {
	c := q.Credential
	if c == nil || !peerName.MatchString(c.Name) || q.Schedule != nil || q.Replication != nil || q.AllowWake || q.Pool != "" || q.Version != "" || q.AuthorizedTarget != "" || len(q.Owner) != 64 || q.Draft != (Draft{Revision: q.Draft.Revision}) {
		return false
	}
	if !(q.Action == "previewCredential" && !q.Confirmed && q.Draft.Revision == "" || q.Action == "applyCredential" && q.Confirmed && q.Draft.Revision != "") {
		return false
	}
	switch c.Operation {
	case "create":
		addr, err := netip.ParseAddr(c.Address)
		if err != nil || addr.Zone() != "" || c.User == "root" || !peerUser.MatchString(c.User) || c.Port < 1 || c.Port > 65535 || len(c.Dataset) > 255 || !replicaName.MatchString(c.Dataset) || !(c.Direction == "pull" || c.Direction == "push" && strings.Contains(c.Dataset, "/")) || len(c.HostKey) > 128 {
			return false
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
		return err == nil && key.Type() == ssh.KeyAlgoED25519 && strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) == c.HostKey && ssh.FingerprintSHA256(key) == c.Fingerprint
	case "activate", "test", "public", "rotate", "unlink":
		return *c == (Credential{Name: c.Name, Operation: c.Operation})
	}
	return false
}

func credential(ctx context.Context, q Request, body string) Result {
	if !q.ValidCredential() {
		return Result{Code: "invalid"}
	}
	c := q.Credential
	data, _ := json.Marshal(c)
	spec := hash(string(data))
	grant := takeReplica(q.Owner)
	expected := ""
	if q.Confirmed {
		if grant.spec != spec || grant.ticket != q.Draft.Revision || !time.Now().Before(grant.expires) {
			return Result{Code: "conflict"}
		}
		expected = grant.revision
	}
	args := []string{c.Operation, c.Name, expected}
	if c.Operation == "create" {
		args = append(args, c.Address, strconv.Itoa(c.Port), c.User, c.HostKey, c.Fingerprint, c.Direction, c.Dataset)
	}
	input, _ := json.Marshal(args)
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", body)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(input)
	output, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			switch exit.ExitCode() {
			case -1, 24:
				return Result{Code: "unknown"}
			case 21:
				return Result{Code: "peer_identity"}
			case 22:
				return Result{Code: "peer_denied"}
			case 23:
				return Result{Code: "peer_unavailable"}
			}
		}
		if ctx.Err() != nil {
			return Result{Code: "unknown"}
		}
		return Result{Code: "conflict"}
	}
	value := strings.TrimSpace(string(output))
	r := Result{Code: "ok"}
	if !q.Confirmed {
		if value == "" {
			return Result{Code: "unknown"}
		}
		status, revision, found := strings.Cut(value, ":")
		if !found {
			revision = value
		}
		switch status {
		case "active", "candidate", "rotating", "incomplete", "absent":
			r.CredentialState = status
		default:
			return Result{Code: "unknown"}
		}
		if status != "incomplete" {
			r.Draft.Revision = issueReplica(q.Owner, spec, revision)
		}
	} else if c.Operation == "create" || c.Operation == "rotate" || c.Operation == "public" {
		if !strings.HasPrefix(value, "restrict,command=") || len(value) > 600 {
			return Result{Code: "unknown"}
		}
		r.Authorization = value
	}
	return r
}

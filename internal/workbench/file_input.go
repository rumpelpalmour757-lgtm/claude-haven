package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
	"github.com/Lee-xeo/Claude-Cage/internal/transfermeta"
	"github.com/Lee-xeo/Claude-Cage/internal/usererror"
)

// The broker belongs to Claude Desktop, not to the VM. An unopened desktop
// is an ordinary empty poll; a failed service must still surface as an error.
const desktopFilesPoll = `state=$(systemctl is-active desktop-session.service 2>/dev/null) || true
case "$state" in
  inactive|activating|deactivating|unknown)
    printf '%s\n' '{"available":false,"uploads":[],"downloads":[],"opens":[]}'
    exit 0 ;;
  active) ;;
  *) printf 'desktop file service state=%s\n' "$state" >&2; exit 1 ;;
esac
`

// Drain stderr even beyond the retained prefix; a noisy child must not block.
type fileControlStderr struct{ data []byte }

func (b *fileControlStderr) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 4096 - len(b.data); remaining > 0 {
		b.data = append(b.data, p[:min(len(p), remaining)]...)
	}
	return n, nil
}

var terminalFileID = regexp.MustCompile(`^[a-f0-9]{16}$`)

func validFileTargetID(target, id string) bool {
	if target == "terminal" {
		return terminalFileID.MatchString(id)
	}
	return browserFileID.MatchString(id)
}

// The guest broker gets the file name from the request URL, not the
// separate name argument used by the terminal transport.
func desktopUploadPath(id, name string) string {
	return "/upload?" + url.Values{"id": {id}, "name": {name}}.Encode()
}

func desktopFileSocket(desktopID string) (string, error) {
	switch desktopID {
	case "", "default":
		return "/run/desktop-session/files.sock", nil
	default:
		if !validClaudeID(desktopID) {
			return "", errors.New("桌面实例标识无效")
		}
		return "/run/desktop-" + desktopID + "/files.sock", nil
	}
}

const desktopFileOwnerLimit = 8192

type desktopFileMeta struct {
	seq      uint64
	pollGen  uint64
	inFlight int
	ended    bool
}

// A request ID is valid only in the controller that received it from the
// selected broker. Keep "default" explicit so a cache miss can never route
// a transfer to the default Desktop.
func (s *Server) rememberDesktopFileOwner(id, desktopID string) bool {
	return s.rememberDesktopFileOwnerInPoll(id, desktopID, 0)
}

func (s *Server) rememberDesktopFileOwnerInPoll(id, desktopID string, pollGen uint64) bool {
	if !browserFileID.MatchString(id) || !validDesktopInstance(desktopID) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.desktopFileOwners[id]; ok {
		if existing != desktopID {
			// Follow-up native actions carry only the request ID. Two brokers
			// claiming it must invalidate both, whichever was polled first.
			s.desktopFileOwners[id] = ""
			meta := s.desktopFileMeta[id]
			if pollGen != 0 {
				meta.pollGen = pollGen
			}
			s.desktopFileSeq++
			meta.seq = s.desktopFileSeq
			if s.desktopFileMeta == nil {
				s.desktopFileMeta = map[string]desktopFileMeta{}
			}
			s.desktopFileMeta[id] = meta
			return false
		}
		if s.desktopFileMeta == nil {
			s.desktopFileMeta = map[string]desktopFileMeta{}
		}
		meta := s.desktopFileMeta[id]
		s.desktopFileSeq++
		meta.seq = s.desktopFileSeq
		if pollGen != 0 {
			meta.pollGen = pollGen
		}
		meta.ended = false
		s.desktopFileMeta[id] = meta
		return true
	}
	if s.desktopFileOwners == nil {
		s.desktopFileOwners = map[string]string{}
	}
	if s.desktopFileMeta == nil {
		s.desktopFileMeta = map[string]desktopFileMeta{}
	}
	if len(s.desktopFileOwners) >= desktopFileOwnerLimit {
		if !s.evictDesktopFileOwnersLocked(time.Now()) {
			return false
		}
	}
	s.desktopFileSeq++
	s.desktopFileOwners[id] = desktopID
	s.desktopFileMeta[id] = desktopFileMeta{seq: s.desktopFileSeq, pollGen: pollGen}
	return true
}

// evictDesktopFileOwnersLocked reclaims bounded capacity while never dropping
// requests advertised in an active poll, actively executing on the host, or
// backed by an unexpired upload receipt. Completed requests are evicted first,
// followed by the least-recently-seen historical entries.
func (s *Server) evictDesktopFileOwnersLocked(now time.Time) bool {
	protectedReceipts := map[string]bool{}
	for _, receipt := range s.uploadReceipts {
		if receipt != nil && receipt.Target == "desktop" && now.Before(receipt.expires) {
			protectedReceipts[receipt.ID] = true
		}
	}
	type candidate struct {
		id    string
		ended bool
		seq   uint64
	}
	candidates := make([]candidate, 0, len(s.desktopFileOwners))
	for id := range s.desktopFileOwners {
		meta := s.desktopFileMeta[id]
		if meta.inFlight > 0 || protectedReceipts[id] {
			continue
		}
		if meta.pollGen != 0 && s.desktopFileActivePolls[meta.pollGen] > 0 {
			continue
		}
		candidates = append(candidates, candidate{id: id, ended: meta.ended, seq: meta.seq})
	}
	if len(candidates) == 0 {
		return false
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].ended != candidates[j].ended {
			return candidates[i].ended
		}
		if candidates[i].seq != candidates[j].seq {
			return candidates[i].seq < candidates[j].seq
		}
		return candidates[i].id < candidates[j].id
	})
	evict := min(1024, len(candidates))
	for _, c := range candidates[:evict] {
		delete(s.desktopFileOwners, c.id)
		delete(s.desktopFileMeta, c.id)
	}
	return len(s.desktopFileOwners) < desktopFileOwnerLimit
}

func (s *Server) beginDesktopFilePoll() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desktopFilePollGen++
	gen := s.desktopFilePollGen
	if s.desktopFileActivePolls == nil {
		s.desktopFileActivePolls = map[uint64]int{}
	}
	s.desktopFileActivePolls[gen]++
	return gen
}

func (s *Server) endDesktopFilePoll(gen uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.desktopFileActivePolls[gen] <= 1 {
		delete(s.desktopFileActivePolls, gen)
	} else {
		s.desktopFileActivePolls[gen]--
	}
}

func (s *Server) pinDesktopFile(id string) func() {
	if !browserFileID.MatchString(id) {
		return func() {}
	}
	s.mu.Lock()
	// Another poll may have evicted the request since its owner was read.
	// A late pin must not recreate metadata without an owner.
	if _, known := s.desktopFileOwners[id]; !known {
		s.mu.Unlock()
		return func() {}
	}
	if s.desktopFileMeta == nil {
		s.desktopFileMeta = map[string]desktopFileMeta{}
	}
	meta := s.desktopFileMeta[id]
	meta.inFlight++
	s.desktopFileSeq++
	meta.seq = s.desktopFileSeq
	s.desktopFileMeta[id] = meta
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		meta, ok := s.desktopFileMeta[id]
		if !ok {
			return
		}
		if meta.inFlight > 0 {
			meta.inFlight--
		}
		s.desktopFileMeta[id] = meta
	}
}

func (s *Server) markDesktopFileEnded(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.desktopFileOwners[id]; !ok {
		return
	}
	if s.desktopFileMeta == nil {
		s.desktopFileMeta = map[string]desktopFileMeta{}
	}
	meta := s.desktopFileMeta[id]
	meta.ended = true
	s.desktopFileMeta[id] = meta
}

var errDesktopFileExpired = errors.New("此文件请求已失效，请在当前桌面重新选择文件")

func (s *Server) desktopFileOwner(id, requested string) (string, error) {
	s.mu.Lock()
	owner, known := s.desktopFileOwners[id]
	if known && validDesktopInstance(owner) && (requested == "" || requested == owner) {
		if s.desktopFileMeta == nil {
			s.desktopFileMeta = map[string]desktopFileMeta{}
		}
		meta := s.desktopFileMeta[id]
		s.desktopFileSeq++
		meta.seq = s.desktopFileSeq
		s.desktopFileMeta[id] = meta
	}
	s.mu.Unlock()
	if !known || !validDesktopInstance(owner) || (requested != "" && requested != owner) {
		return "", errDesktopFileExpired
	}
	if err := s.allowEnvironmentDesktop(owner); err != nil {
		return "", err
	}
	return owner, nil
}

// Never discover brokers by scanning the guest. Leftover services from a
// previous installation have no authority to supply files to this controller.
func desktopFilePollScript(asWorkUser, desktopID string) (string, error) {
	if !validDesktopInstance(desktopID) {
		return "", errDesktopFileExpired
	}
	sock, err := desktopFileSocket(desktopID)
	if err != nil {
		return "", err
	}
	check := desktopFilesPoll
	if desktopID != "default" {
		check = strings.ReplaceAll(check, "desktop-session.service", "desktop-"+desktopID+".service")
	}
	return check + asWorkUser + "curl -q --fail --silent --show-error --max-time 5 --unix-socket " + shellescape.Quote(sock) + " -X GET http://localhost/requests", nil
}

// Project only the selected broker's request arrays. No guest-provided
// desktop tag or nested source can redirect the follow-up to another socket.
func (s *Server) desktopFilePollResult(desktopID string, raw map[string]any) (map[string]any, error) {
	return s.desktopFilePollResultInPoll(desktopID, raw, 0)
}

func (s *Server) desktopFilePollResultInPoll(desktopID string, raw map[string]any, pollGen uint64) (map[string]any, error) {
	if err := s.allowEnvironmentDesktop(desktopID); err != nil {
		return nil, err
	}
	if _, multiple := raw["sources"]; multiple {
		return nil, errDesktopFileExpired
	}
	available, present := raw["available"].(bool)
	result := map[string]any{"available": !present || available}
	for _, field := range []string{"uploads", "downloads", "opens"} {
		items := []any{}
		seen := map[string]bool{}
		list, _ := raw[field].([]any)
		for _, value := range list {
			item, _ := value.(map[string]any)
			id, _ := item["id"].(string)
			owner, tagged := item["desktop"]
			if (present && !available) || (tagged && owner != desktopID) || seen[id] || !s.rememberDesktopFileOwnerInPoll(id, desktopID, pollGen) {
				continue
			}
			seen[id] = true
			if field == "opens" {
				// The actual host target is resolved only after consent. Do
				// not present guest-supplied display text as a verified name.
				item = map[string]any{"id": id}
			}
			item["desktop"] = desktopID
			item["target"] = "desktop"
			items = append(items, item)
		}
		result[field] = items
	}
	return result, nil
}

const desktopPollLimit = 256 << 10

// Pass only registered, validated units to systemd. The positional order,
// not a guest-provided ID or source map, determines each broker's owner.
func desktopBatchScript(user string, entries []desktopEntry) (string, error) {
	var units []string
	for _, entry := range entries {
		if !validDesktopInstance(entry.ID) {
			return "", errDesktopFileExpired
		}
		id := entry.ID
		if id == "default" {
			id = "session"
		}
		units = append(units, "desktop-"+id+".service")
	}
	if len(units) == 0 {
		return "", errDesktopFileExpired
	}
	const poll = `export LC_ALL=C
snapshot=$(systemctl show --property=Id,ActiveState "$@") || exit 1
declare -A states
unit=
active=
while IFS='=' read -r field value; do
  case "$field" in
    Id) unit=$value ;;
    ActiveState) active=$value ;;
    "")
      if [[ "$unit" =~ ^desktop-(session|[0-9a-f]{24})\.service$ ]]; then
        states["$unit"]=$active
      fi
      unit=
      active= ;;
  esac
done <<< "$snapshot"$'\n'
for unit in "$@"; do
  case "${states[$unit]-}" in
    inactive|activating|deactivating|unknown) body='{"available":false}' ;;
    active)
      body=$(curl -q --fail --silent --show-error --max-time 5 --max-filesize 262144 --unix-socket "/run/${unit%.service}/files.sock" -X GET http://localhost/requests) || exit 1 ;;
    *) exit 1 ;;
  esac
  printf '%d\n%s' "${#body}" "$body"
done`
	return `work_user=` + shellescape.Quote(user) + `
as_user=()
if [ "$(id -un)" != "$work_user" ]; then as_user=(sudo -H -u "$work_user"); fi
exec "${as_user[@]}" /bin/bash --noprofile --norc -c ` + shellescape.Quote(poll) + " -- " + strings.Join(units, " "), nil
}

func (s *Server) readDesktopBatch(ctx context.Context, script string, entries []desktopEntry) (map[string]map[string]any, error) {
	// One length prefix per socket prevents a malformed JSON body from
	// inserting a second response under a different broker's identity.
	output, stderr, err := s.guestSharedInput(ctx, script, nil, len(entries)*(desktopPollLimit+8))
	if err != nil {
		_ = diagnostics.New(s.profile).Record("error", "desktop-files", fmt.Sprintf("batch=%d exit=%v context=%v", len(entries), err, ctx.Err()))
		return nil, executionFailure("连接文件传递服务", err, stderr)
	}
	replies := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		line, rest, ok := bytes.Cut(output, []byte{'\n'})
		length, err := strconv.Atoi(string(line))
		if !ok || len(line) > 6 || err != nil || length < 1 || length > desktopPollLimit || length > len(rest) {
			return nil, errDesktopFileExpired
		}
		var raw map[string]any
		if json.Unmarshal(rest[:length], &raw) != nil || raw == nil || replies[entry.ID] != nil {
			return nil, errDesktopFileExpired
		}
		if _, mixed := raw["sources"]; mixed {
			return nil, errDesktopFileExpired
		}
		replies[entry.ID] = raw
		output = rest[length:]
	}
	if len(output) != 0 {
		return nil, errDesktopFileExpired
	}
	return replies, nil
}

func (s *Server) pollAllDesktopFiles(ctx context.Context) (map[string]any, error) {
	revision := s.desktopCatalogRevision.Load()
	list, err := s.registeredFileDesktops()
	if err != nil {
		return nil, err
	}
	entries := list.desktopInstances(nil)
	if len(entries) < 2 {
		return s.pollFileDesktops(entries, func(desktopID string) (map[string]any, error) {
			return s.guestFilesForDesktop(ctx, desktopID, "desktop", "GET", "/requests", nil, "")
		})
	}

	profile, err := guestprofile.Load(s.profile)
	if err != nil {
		return nil, err
	}
	// Keep each command below the shared control session's response limit.
	const batch = (guestSessionOutputMaximum - 256) / (desktopPollLimit + 8)
	var replies map[string]map[string]any
	return s.pollFileDesktops(entries, func(desktopID string) (map[string]any, error) {
		if len(replies) == 0 {
			if revision != s.desktopCatalogRevision.Load() || len(entries) == 0 {
				return nil, errDesktopFileExpired
			}
			chunk := entries[:min(batch, len(entries))]
			entries = entries[len(chunk):]
			script, err := desktopBatchScript(profile.WorkUser(), chunk)
			if err != nil {
				return nil, err
			}
			replies, err = s.readDesktopBatch(ctx, script, chunk)
			if err != nil {
				return nil, err
			}
		}
		raw := replies[desktopID]
		if raw == nil || revision != s.desktopCatalogRevision.Load() {
			return nil, errDesktopFileExpired
		}
		delete(replies, desktopID)
		return raw, nil
	})
}

// Validate the account list and its mode in a single snapshot. A corrupt
// standard manifest must never silently downgrade to legacy default routing.
func (s *Server) registeredFileDesktops() (claudeAccountList, error) {
	s.claudeAccounts.mu.Lock()
	defer s.claudeAccounts.mu.Unlock()
	list, err := s.loadClaudeAccounts()
	if err != nil {
		return claudeAccountList{}, err
	}
	if !list.Standard && list.desktopCount() != 1 {
		return claudeAccountList{}, errEnvironmentShared
	}
	return list, nil
}

// The host registry is the allowlist. Never scan /run for other brokers or
// accept a guest-provided map of sources. Separate replies also keep a
// malformed response from adding requests under a sibling desktop's name.
func (s *Server) pollRegisteredDesktopFiles(poll func(string) (map[string]any, error)) (map[string]any, error) {
	list, err := s.registeredFileDesktops()
	if err != nil {
		return nil, err
	}
	return s.pollFileDesktops(list.desktopInstances(nil), poll)
}

func (s *Server) pollFileDesktops(entries []desktopEntry, poll func(string) (map[string]any, error)) (map[string]any, error) {
	pollGen := s.beginDesktopFilePoll()
	defer s.endDesktopFilePoll(pollGen)
	var results []map[string]any
	available := false
	for _, entry := range entries {
		raw, err := poll(entry.ID)
		if err != nil {
			return nil, err
		}
		result, err := s.desktopFilePollResultInPoll(entry.ID, raw, pollGen)
		if err != nil {
			return nil, err
		}
		available = available || result["available"] == true
		results = append(results, result)
	}
	// A late reply may have invalidated an earlier ID. Check after all
	// brokers have replied, including before showing any native chooser.
	merged := map[string]any{"available": available}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, field := range []string{"uploads", "downloads", "opens"} {
		items := []any{}
		for _, result := range results {
			for _, value := range result[field].([]any) {
				item := value.(map[string]any)
				if s.desktopFileOwners[item["id"].(string)] == item["desktop"] {
					items = append(items, item)
				}
			}
		}
		merged[field] = items
	}
	return merged, nil
}

// Desktop requests use the private session socket, carried over the existing
// SSH connection. Directory selections use an authorized project's guest path.
func (s *Server) guestFiles(ctx context.Context, target, method, path string, body io.Reader, name string) (map[string]any, error) {
	return s.guestFilesForDesktop(ctx, "default", target, method, path, body, name)
}

func (s *Server) guestFilesForDesktop(ctx context.Context, desktopID, target, method, path string, body io.Reader, name string) (map[string]any, error) {
	if target == "desktop" {
		if err := s.allowEnvironmentDesktop(desktopID); err != nil {
			return nil, err
		}
	} else if target != "terminal" {
		return nil, errors.New("文件目标无效")
	}
	asWorkUser, err := s.linuxTemplate("sudo -H -u cage ")
	if err != nil {
		return nil, err
	}
	var script string
	poll := target == "desktop" && method == "GET" && path == "/requests"
	limit := int64(64 << 10)
	if poll {
		limit = desktopPollLimit
		script, err = desktopFilePollScript(asWorkUser, desktopID)
		if err != nil {
			return nil, err
		}
	} else if target == "terminal" {
		script = asWorkUser + "/usr/local/libexec/desktop-files --save-file " + shellescape.Quote(name)
	} else {
		sock, sockErr := desktopFileSocket(desktopID)
		if sockErr != nil {
			return nil, sockErr
		}
		script = asWorkUser + "curl --silent --show-error --max-time 1800 --write-out '\\nCAGE_FILE_HTTP:%{http_code}' --unix-socket " + shellescape.Quote(sock) + " -X " + method
		if body != nil {
			script += " --upload-file -"
		}
		script += " " + shellescape.Quote("http://localhost"+path)
	}
	var stderr fileControlStderr
	var data []byte
	var readErr error
	if poll {
		// A list with many downloads can exceed the default 64 KiB. The
		// shared and direct SSH transports must use the same cap.
		var detail string
		data, detail, err = s.guestSharedInput(ctx, script, nil, desktopPollLimit+1)
		stderr.data = []byte(detail)
	} else {
		command := "exec /bin/bash --noprofile --norc -c " + shellescape.Quote(script)
		cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", command)
		cmd.Stderr = &stderr
		cmd.Stdin = body
		pipe, pipeErr := cmd.StdoutPipe()
		if pipeErr != nil {
			return nil, pipeErr
		}
		if err = cmd.Start(); err != nil {
			return nil, usererror.Wrap("连接文件传递服务", err, "请确认 Cage 安装完整，环境已经启动；持续失败时在设置中导出诊断包。")
		}
		data, readErr = io.ReadAll(io.LimitReader(pipe, limit+65))
		if readErr != nil || int64(len(data)) > limit+64 {
			_ = cmd.Process.Kill()
		}
		err = cmd.Wait()
	}
	httpStatus := 0
	if at := bytes.LastIndex(data, []byte("\nCAGE_FILE_HTTP:")); at >= 0 && target != "terminal" {
		httpStatus, _ = strconv.Atoi(strings.TrimSpace(string(data[at+len("\nCAGE_FILE_HTTP:"):])))
		data = data[:at]
	}
	var result map[string]any
	decodeErr := json.Unmarshal(data, &result)
	if err != nil || readErr != nil || int64(len(data)) > limit || decodeErr != nil || result == nil || httpStatus >= 400 {
		// No response body, filename, request ID or query string enters the log.
		route := strings.SplitN(path, "?", 2)[0]
		_ = diagnostics.New(s.profile).Record("error", "desktop-files", fmt.Sprintf("target=%s method=%s route=%s exit=%v read=%v invalid_json=%t oversized=%t context=%v stderr=%s", target, method, route, err, readErr, decodeErr != nil || result == nil, int64(len(data)) > limit, ctx.Err(), stderr.data))
		switch {
		case ctx.Err() != nil:
			return nil, usererror.Wrap("传递文件", ctx.Err(), "请确认环境仍在运行；恢复连接后重新选择文件，并核对目标是否已收到文件。")
		case httpStatus >= 400:
			return nil, fileServiceFailure(httpStatus, data)
		case err != nil:
			return nil, executionFailure("连接文件传递服务", err, string(stderr.data))
		case readErr != nil:
			return nil, usererror.Wrap("读取文件传递结果", readErr, "结果没有完整返回，请恢复连接后核对文件是否已收到。")
		case int64(len(data)) > limit:
			return nil, fmt.Errorf("读取文件传递结果失败：服务返回的数据超过 %d KiB。请分批处理文件；持续出现时导出诊断包。", limit>>10)
		default:
			return nil, errors.New("读取文件传递结果失败：服务没有返回有效的文件记录。请重新打开接收文件的应用；旧环境请先更新环境组件。")
		}
	}
	return result, nil
}

func (s *Server) fileTargetReady(target, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready {
		return false
	}
	if target == "terminal" {
		terminal := s.terminals.get(id)
		if terminal == nil {
			return false
		}
		terminal.mu.Lock()
		defer terminal.mu.Unlock()
		return !terminal.closed
	}
	return target == "browser" || target == "desktop"
}

// projectReadCheck makes the shared folder answer one request that no cache
// can serve: the lookup of a name that does not exist. A stalled SSHFS
// transport can still return cached attributes and directory listings.
const projectReadCheck = `import os, sys
try:
    os.lstat(os.path.join(sys.argv[1], "." + os.urandom(8).hex()))
except FileNotFoundError:
    pass
`

var errProjectUnreadable = errors.New("项目文件夹暂时无法读取，请检查共享连接后重试。持续失败时，请保存工作后重启环境")

// checkProjectReadable bounds the check, so a stalled share fails this
// handoff within seconds instead of blocking the Claude Desktop file service.
// It leaves the transport and mount in place for writes still in progress.
func (s *Server) checkProjectReadable(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, projectReadTimeout+2*time.Second)
	defer cancel()
	if _, err := s.guest(ctx, projectReadCommand(path, projectReadTimeout)); err != nil {
		return errProjectUnreadable
	}
	return nil
}

const projectReadTimeout = 3 * time.Second

func projectReadCommand(path string, limit time.Duration) string {
	check := "mountpoint -q -- " + shellescape.Quote(path) + " && exec /usr/bin/python3 -I -c " + shellescape.Quote(projectReadCheck) + " " + shellescape.Quote(path)
	seconds := strconv.FormatFloat(limit.Seconds(), 'f', -1, 64)
	return "exec timeout --kill-after=1s " + seconds + "s /bin/sh -c " + shellescape.Quote(check)
}

func (s *Server) fileInputAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Target    string  `json:"target"`
		ID        string  `json:"id"`
		Desktop   string  `json:"desktop,omitempty"`
		Kind      string  `json:"kind"`
		X         float64 `json:"x"`
		Y         float64 `json:"y"`
		Surface   string  `json:"surface,omitempty"`
		Workspace string  `json:"workspace"`
		Window    uint32  `json:"window,omitempty"`
		PID       int32   `json:"pid,omitempty"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	action := r.PathValue("action")
	if action != "start" && action != "finish" && action != "cancel" && action != "directory" && action != "download-retry" {
		http.NotFound(w, r)
		return
	}
	if input.Desktop != "" && input.Desktop != "default" && !validClaudeID(input.Desktop) {
		http.Error(w, "桌面实例标识无效", 400)
		return
	}
	if !(action == "start" && (input.Target == "browser" && input.ID != "" && len(input.ID) <= 256 || input.Target == "desktop")) && !validFileTargetID(input.Target, input.ID) {
		http.Error(w, "文件目标无效", 400)
		return
	}
	if !s.fileTargetReady(input.Target, input.ID) {
		http.Error(w, "文件目标已关闭或环境尚未就绪", 409)
		return
	}
	if action == "start" && input.Kind != "drop" && input.Kind != "paste" {
		http.Error(w, "文件传递方式无效", 400)
		return
	}
	if (action == "directory" || action == "download-retry") && input.Target != "desktop" {
		http.Error(w, "文件夹目标无效", 400)
		return
	}
	if action == "directory" {
		if !s.lockProjectOperation(r.Context()) {
			http.Error(w, "另一个操作仍在进行，请稍候", 409)
			return
		}
		defer s.op.Unlock()
		if !s.fileTargetReady("desktop", input.ID) || s.busy() {
			http.Error(w, "环境尚未就绪或正在处理其他操作，请稍后重试", 409)
			return
		}
	}
	desktopID := input.Desktop
	if input.Target == "desktop" {
		var err error
		if action == "start" {
			if desktopID == "" && !s.standardDesktops() {
				desktopID = "default"
			}
			if !validDesktopInstance(desktopID) || s.allowEnvironmentDesktop(desktopID) != nil {
				http.Error(w, errDesktopFileExpired.Error(), http.StatusConflict)
				return
			}
		} else {
			desktopID, err = s.desktopFileOwner(input.ID, input.Desktop)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			defer s.pinDesktopFile(input.ID)()
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if action == "finish" || action == "cancel" {
		s.clearUploadReceipts(input.Target, input.ID)
	}
	body, _ := json.Marshal(input)
	if action == "directory" {
		if input.Workspace == "" {
			http.Error(w, "请选择已打开的项目", 400)
			return
		}
		workspace, err := s.connectProject(input.Workspace, false)
		if err != nil {
			requestError(w, err)
			return
		}
		path := guestPath(workspace)
		// The environment folder is a local guest directory; client mounts
		// keep their own liveness checks.
		if workspace != s.environmentDir() && !isClientMountPath(workspace) {
			if err := s.checkProjectReadable(ctx, path); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
		}
		body, _ = json.Marshal(map[string]string{"id": input.ID, "path": path})
	}
	if input.Target == "terminal" {
		jsonReply(w, map[string]any{"ok": true, "id": input.ID})
		return
	}
	if input.Target == "browser" {
		s.mu.Lock()
		token := s.credentials.Token
		s.mu.Unlock()
		data, err := s.guestAPI(ctx, token, "POST", "/upload-"+action, body)
		if err != nil {
			requestError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
		return
	}
	result, err := s.guestFilesForDesktop(ctx, desktopID, "desktop", "POST", "/"+action, bytes.NewReader(body), "")
	if err != nil {
		requestError(w, err)
		return
	}
	if action == "start" {
		if id, _ := result["id"].(string); !s.rememberDesktopFileOwner(id, desktopID) {
			http.Error(w, errDesktopFileExpired.Error(), http.StatusConflict)
			return
		}
	} else if action == "finish" || action == "cancel" {
		s.markDesktopFileEnded(input.ID)
	}
	jsonReply(w, result)
}

func (s *Server) desktopFileRequests(w http.ResponseWriter, r *http.Request) {
	if !s.fileTargetReady("desktop", "") {
		http.Error(w, "环境尚未就绪", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	result, err := s.pollAllDesktopFiles(ctx)
	if err != nil {
		// Service/transport failures are not invalid user input. pollAllDesktopFiles has
		// already recorded the bounded diagnostic, including the real exit code.
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	if err = s.rememberDesktopDownloads(result); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	jsonReply(w, result)
}

// Register completed exports before the UI can ask a native bridge to save them.
// Guest paths are never accepted as arbitrary host paths.
func (s *Server) rememberDesktopDownloads(result map[string]any) error {
	list, err := s.registeredFileDesktops()
	if err != nil {
		return err
	}
	items, _ := result["downloads"].([]any)
	downloads := make([]any, 0, len(items))
	for _, value := range items {
		item, _ := value.(map[string]any)
		id, _ := item["id"].(string)
		name, _ := item["name"].(string)
		if !browserFileID.MatchString(id) || !browserFileName(name) {
			continue
		}
		var desktop string
		if list.Standard {
			desktop, _ = item["desktop"].(string)
			s.mu.Lock()
			bound := s.desktopFileOwners[id]
			s.mu.Unlock()
			if !list.hasDesktop(desktop) || bound != desktop {
				continue
			}
		} else if owner, tagged := item["desktop"]; tagged {
			tag, _ := owner.(string)
			if !list.hasDesktop(tag) {
				continue
			}
		}
		item["target"] = "desktop"
		s.resolveSharedDesktopDownload(item, id, name, desktop)
		downloads = append(downloads, item)
	}
	result["downloads"] = downloads
	return nil
}

func (s *Server) resolveSharedDesktopDownload(item map[string]any, id, name, desktop string) {
	path, _ := item["path"].(string)
	delete(item, "path")
	if item["state"] != "saved" {
		return
	}
	// A host receipt survives a change of download directory or a Save As.
	if saved, err := readSavedDownload(s.profile, id); err == nil {
		if saved.Desktop != desktop {
			item["state"], item["retryable"], item["error"] = "failed", false, errDesktopFileExpired.Error()
			return
		}
		item["name"], item["path"] = saved.Name, saved.Path
		return
	}
	root := s.environmentDir()
	if path != strings.TrimRight(guestPath(root), "/")+"/Downloads/"+name {
		item["state"], item["retryable"], item["error"] = "failed", false, "无法确认这条下载记录的本机保存位置。"
		return
	}
	hostPath := filepath.Join(root, "Downloads", name)
	if err := rememberDownload(s.profile, SavedDownload{ID: id, Name: name, Path: hostPath, Desktop: desktop}, true); err != nil {
		item["state"], item["retryable"], item["error"] = "failed", false, "无法记录这次下载的本机保存位置。"
		return
	}
	item["path"] = hostPath
}

func (s *Server) fileInputUpload(w http.ResponseWriter, r *http.Request) {
	target, id, name := r.PathValue("target"), r.PathValue("id"), r.URL.Query().Get("name")
	if !validFileTargetID(target, id) || !browserFileName(name) {
		http.Error(w, "文件名或上传目标无效", 400)
		return
	}
	if !s.fileTargetReady(target, id) {
		http.Error(w, "文件目标已关闭或环境尚未就绪", 409)
		return
	}
	if target == "browser" {
		s.browserUpload(w, r)
		return
	}
	if r.ContentLength > browserFileLimit {
		http.Error(w, "每个文件不能超过 2 GB", 413)
		return
	}
	desktopID := ""
	if target == "desktop" {
		var err error
		desktopID, err = s.desktopFileOwner(id, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		defer s.pinDesktopFile(id)()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, browserFileLimit)
	prepared, err := transfermeta.Prepare(name, r.Body, r.ContentLength, s.transferOptions())
	if err != nil {
		transferMetadataError(w, err)
		return
	}
	defer prepared.Close()
	if prepared.Unclean {
		w.Header().Set("X-Cage-Metadata-Warning", "metadata-may-remain")
	}
	item, valid := s.beginUploadReceipt(r, desktopID)
	if !valid {
		w.Header().Set("X-Haven-Upload-Check", "receipt")
		http.Error(w, "文件确认请求无效", http.StatusConflict)
		return
	}
	defer s.completeUploadReceipt(item, nil, -1)
	result, err := s.guestFilesForDesktop(ctx, desktopID, target, "POST", desktopUploadPath(id, name), prepared.Body, name)
	if err != nil {
		requestError(w, err)
		return
	}
	s.completeUploadReceipt(item, result, prepared.Size)
	if target == "terminal" {
		path, _ := result["path"].(string)
		// A desktop helper started before the environment was updated still
		// answers with the former data directory.
		valid := (s.linuxPathHasPrefix(path, "/home/cage/.local/share/workbench/attachments/files/") || s.linuxPathHasPrefix(path, "/home/cage/.local/share/cage/attachments/files/")) && !strings.ContainsAny(path, "\x00\r\n")
		if !valid {
			http.Error(w, "文件保存路径无效", 502)
			return
		}
	}
	jsonReply(w, result)
}

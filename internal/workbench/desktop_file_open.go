package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/paths"
)

type desktopFileOpen struct {
	ID      string `json:"id,omitempty"`
	Path    string `json:"path,omitempty"`
	Action  string `json:"action,omitempty"`
	Handled bool   `json:"handled,omitempty"`
}

// Resolve a guest path against one host root, never against the host filesystem root.
// Both lexical traversal and a host-side symlink/junction out of the root are denied.
func resolveFileWithinRoot(guest, rootHost, outsideErr, typeErr string) (string, bool, error) {
	if !pathpkg.IsAbs(guest) || pathpkg.Clean(guest) != guest || strings.ContainsAny(guest, "\x00\\") {
		return "", false, errors.New("文件位置无效")
	}
	root := strings.TrimRight(guestPath(rootHost), "/")
	if guest != root && !strings.HasPrefix(guest, root+"/") {
		return "", false, nil
	}
	hostRoot, err := paths.Resolve(rootHost)
	if err != nil {
		return "", false, nil
	}
	target, err := paths.Resolve(filepath.Join(hostRoot, filepath.FromSlash(strings.TrimPrefix(guest, root))))
	if err != nil {
		return "", true, errors.New("文件已移动、删除或无法访问")
	}
	relative, err := filepath.Rel(hostRoot, target)
	_, inside := paths.In(paths.Host(target), paths.Host(hostRoot))
	if err != nil || !inside || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", true, errors.New(outsideErr)
	}
	info, err := os.Stat(target)
	if err != nil || (!info.Mode().IsRegular() && !info.IsDir()) {
		return "", true, errors.New(typeErr)
	}
	return target, true, nil
}

// Resolve a guest path against directory grants, never against the host root.
// Both lexical traversal and a host-side symlink out of the project are denied.
func resolveProjectFilePath(guest string, projects []string) (string, error) {
	if !pathpkg.IsAbs(guest) || pathpkg.Clean(guest) != guest || strings.ContainsAny(guest, "\x00\\") {
		return "", errors.New("文件位置无效")
	}
	for _, project := range projects {
		if isClientMountPath(project) {
			continue
		}
		target, matched, err := resolveFileWithinRoot(
			guest,
			project,
			"文件指向 Cage 项目目录之外，无法打开",
			"请选择 Cage 项目中的普通文件或文件夹",
		)
		if matched {
			return target, err
		}
	}
	return "", errors.New("只能打开 Cage 项目目录中的文件和文件夹")
}

func resolveDownloadDirFilePath(guest, envDir string) (string, bool, error) {
	if envDir == "" || !pathpkg.IsAbs(guest) || pathpkg.Clean(guest) != guest || strings.ContainsAny(guest, "\x00\\") {
		return "", false, nil
	}
	physical, err := paths.Resolve(envDir)
	if err != nil {
		return "", false, nil
	}
	root := filepath.Join(physical, "Downloads")
	for _, spelling := range []string{filepath.Join(envDir, "Downloads"), root} {
		guestRoot := guestPath(spelling)
		if guest != guestRoot && !strings.HasPrefix(guest, guestRoot+"/") {
			continue
		}
		target, err := paths.Resolve(filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(guest, guestRoot))))
		if err != nil {
			return "", true, errors.New("文件已移动、删除或无法访问")
		}
		// Anchor the grant to the environment. Downloads itself is guest-writable
		// and can have been replaced since the file was published.
		relative, err := filepath.Rel(root, target)
		if err != nil || (relative != "." && !filepath.IsLocal(relative)) {
			return "", true, errors.New("文件指向下载目录之外，无法打开")
		}
		return target, true, nil
	}
	return "", false, nil
}

// The controller resolves grants, but the native helper must recheck the
// location before presenting it. A guest can replace files between the two.
func checkRevealTarget(target string) error {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target || !localRevealPath(target) {
		return errors.New("文件位置无效")
	}
	resolved, err := paths.Resolve(target)
	if err != nil || !paths.Equal(paths.Host(resolved), paths.Host(target)) {
		return errors.New("文件位置已变化或无法访问")
	}
	info, err := os.Lstat(target)
	if err != nil || (!info.Mode().IsRegular() && !info.IsDir()) {
		return errors.New("文件已移动、删除或无法访问")
	}
	return nil
}

func (s *Server) resolveDesktopDownloadOpen(downloadID, guest string, directory bool, desktop string) (string, error) {
	if !browserFileID.MatchString(downloadID) {
		return "", errors.New("下载标识无效")
	}
	var bindOnReveal bool
	if saved, err := readSavedDownload(s.profile, downloadID); err == nil {
		if saved.Desktop != desktop {
			return "", errDesktopFileExpired
		}
		if file, openErr := openDownloadedFile(saved.Path); openErr == nil {
			file.Close()
			return saved.Path, nil
		}
		if directory {
			parent := filepath.Dir(saved.Path)
			if resolved, err := paths.Resolve(parent); err == nil && paths.Equal(paths.Host(resolved), paths.Host(parent)) {
				if info, err := os.Stat(resolved); err == nil && info.IsDir() {
					return resolved, nil
				}
			}
		}
	} else if desktop != "" {
		// A broker can publish a new download while claiming an existing open
		// request. Only a missing receipt and an unbound ID allow first use.
		s.mu.Lock()
		_, known := s.desktopFileOwners[downloadID]
		s.mu.Unlock()
		if !known && os.IsNotExist(err) {
			bindOnReveal = true
		} else if _, err := s.desktopFileOwner(downloadID, desktop); err != nil {
			return "", errDesktopFileExpired
		}
	}
	// The publishing Desktop already supplied its staged path in the claim.
	// This also works before the first downloads poll creates a local receipt.
	target, matched, err := resolveDownloadDirFilePath(guest, s.environmentDir())
	if err != nil {
		return "", err
	}
	if !matched {
		return "", errors.New("文件已移动、删除或无法访问")
	}
	if bindOnReveal {
		// New exports are published directly under Downloads. A directory
		// claim names Downloads itself, never an arbitrary child directory.
		expected := filepath.Join(s.environmentDir(), "Downloads")
		if !directory {
			name := pathpkg.Base(guest)
			if !browserFileName(name) {
				return "", errDesktopFileExpired
			}
			expected = filepath.Join(expected, name)
		}
		info, err := os.Lstat(expected)
		if err != nil || guest != guestPath(expected) || info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) {
			return "", errDesktopFileExpired
		}
		if err := checkRevealTarget(target); err != nil {
			return "", err
		}
		if s.allowEnvironmentDesktop(desktop) != nil || !s.rememberDesktopFileOwner(downloadID, desktop) {
			return "", errDesktopFileExpired
		}
	}
	return target, nil
}

func (s *Server) desktopFileOpenAction(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID    string `json:"id"`
		Stage string `json:"stage"`
		Error string `json:"error"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !browserFileID.MatchString(input.ID) || (input.Stage != "claim" && input.Stage != "complete") {
		http.Error(w, "文件打开请求无效", 400)
		return
	}
	if !s.fileTargetReady("desktop", "") {
		http.Error(w, "环境尚未就绪", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	desktopID, err := s.desktopFileOwner(input.ID, "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	defer s.pinDesktopFile(input.ID)()
	body, _ := json.Marshal(input)
	result, err := s.guestFilesForDesktop(ctx, desktopID, "desktop", "POST", "/open-"+input.Stage, bytes.NewReader(body), "")
	if err != nil {
		requestError(w, err)
		return
	}
	if input.Stage == "complete" {
		s.markDesktopFileEnded(input.ID)
		jsonReply(w, result)
		return
	}
	if result["handled"] == true {
		jsonReply(w, desktopFileOpen{Handled: true})
		return
	}
	if err = s.allowEnvironmentDesktop(desktopID); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	claim, err := s.desktopRevealClaim(input.ID, result)
	if err != nil {
		body, _ = json.Marshal(map[string]string{"id": input.ID, "error": err.Error()})
		cleanup, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelCleanup()
		_, _ = s.guestFilesForDesktop(cleanup, desktopID, "desktop", "POST", "/open-complete", bytes.NewReader(body), "")
		requestError(w, err)
		return
	}
	jsonReply(w, claim)
}

// "open" is a legacy guest request, never a host command. Even a directory
// can be replaced or handled as an application by the operating system.
func (s *Server) desktopRevealClaim(id string, result map[string]any) (desktopFileOpen, error) {
	if message, _ := result["error"].(string); message != "" {
		return desktopFileOpen{}, errors.New(message)
	}
	guest, _ := result["path"].(string)
	action, _ := result["action"].(string)
	download, hasDownload := result["download_id"]
	downloadID, _ := download.(string)
	directory, isDirectory := result["directory"].(bool)
	_, hasDirectory := result["directory"]
	if result["id"] != id || (action != "open" && action != "reveal") ||
		!pathpkg.IsAbs(guest) || pathpkg.Clean(guest) != guest || strings.ContainsAny(guest, "\x00\\") ||
		(hasDownload && !browserFileID.MatchString(downloadID)) || (hasDirectory && !isDirectory) ||
		(result["error"] != nil && result["error"] != "") {
		return desktopFileOpen{}, errors.New("文件操作请求无效")
	}
	var target string
	var err error
	if hasDownload {
		var desktop string
		if s.standardDesktops() {
			desktop, err = s.desktopFileOwner(id, "")
			if err != nil {
				return desktopFileOpen{}, err
			}
		}
		target, err = s.resolveDesktopDownloadOpen(downloadID, guest, directory, desktop)
	} else if resolved, matched, resolveErr := resolveDownloadDirFilePath(guest, s.environmentDir()); matched {
		target, err = resolved, resolveErr
	} else {
		var projects []string
		projects, err = s.projectPaths()
		if err == nil {
			target, err = resolveProjectFilePath(guest, projects)
		}
	}
	if err != nil {
		return desktopFileOpen{}, err
	}
	if err := checkRevealTarget(target); err != nil {
		return desktopFileOpen{}, err
	}
	return desktopFileOpen{ID: id, Path: target, Action: "reveal"}, nil
}

// DesktopFileForConnection consumes one pending app request. The web bridge
// supplies only an opaque ID; the authenticated local controller owns its path.
func DesktopFileForConnection(configPath, connectionID, id string) (map[string]any, error) {
	if !browserFileID.MatchString(id) {
		return nil, errors.New("文件打开标识无效")
	}
	client, err := connectController(filepath.Dir(configPath))
	if err != nil {
		return nil, err
	}
	defer client.close()
	entry, _ := url.Parse(client.launch.URL)
	status, err := client.call("POST", "/api/session", map[string]string{"token": entry.Fragment}, nil)
	if err != nil || status != 200 {
		return nil, errors.New("无法连接文件操作会话")
	}
	connection, err := client.bindConnection(connectionID)
	if err != nil {
		return nil, err
	}
	var request desktopFileOpen
	err = desktopOpenCall(client, map[string]string{"id": id, "stage": "claim"}, &request)
	if err != nil {
		return nil, err
	}
	if request.Handled {
		return map[string]any{"handled": true}, nil
	}
	if connection.Mode == "remote" {
		err = errors.New("此文件位于远程环境，请先在下载列表中保存到本机")
	} else if connection.Mode != "local" || request.ID != id || request.Action != "reveal" {
		err = errors.New("文件打开响应无效")
	} else {
		err = revealHostLocation(request.Path)
	}
	message := ""
	if err != nil {
		message = err.Error()
	}
	completeErr := desktopOpenCall(client, map[string]string{"id": id, "stage": "complete", "error": message}, nil)
	if err != nil {
		return nil, err
	}
	if completeErr != nil {
		return nil, completeErr
	}
	return map[string]any{"ok": true}, nil
}

func desktopOpenCall(client *controllerClient, input map[string]string, output any) error {
	body, _ := json.Marshal(input)
	request, _ := http.NewRequest("POST", client.origin+"/api/input/files/desktop/open", bytes.NewReader(body))
	request.Header.Set("Origin", client.origin)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.client.Do(request)
	if err != nil {
		return errors.New("文件操作连接已中断，请重新打开")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 {
		return errors.New("文件操作响应无效")
	}
	if response.StatusCode != http.StatusOK {
		message := strings.TrimSpace(string(data))
		if message == "" {
			message = "文件打开请求已失效，请重新操作"
		}
		return errors.New(message)
	}
	if output != nil && json.Unmarshal(data, output) != nil {
		return errors.New("文件操作响应无效")
	}
	return nil
}

func revealHostLocation(path string) error {
	return revealCheckedLocation(path, revealHostFile)
}

// Revealing a project file or existing download must be read-only. Internet
// zone tags belong on new, host-owned copies before publication.
func revealCheckedLocation(path string, reveal func(context.Context, string) error) error {
	if err := checkRevealTarget(path); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return reveal(ctx, path)
}

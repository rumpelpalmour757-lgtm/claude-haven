package workbench

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

type SavedDownload struct {
	Desktop    string    `json:"desktop,omitempty"`
	InstanceID string    `json:"instance_id,omitempty"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	SavedAt    time.Time `json:"saved_at"`
}

func savedDownloadPath(profile, id string) string {
	return filepath.Join(profile, "browser-downloads", id+".json")
}
func readSavedDownload(profile, id string) (SavedDownload, error) {
	var saved SavedDownload
	if !browserFileID.MatchString(id) {
		return saved, errors.New("下载标识无效")
	}
	path := savedDownloadPath(profile, id)
	if err := host.CheckPrivateFile(path); err != nil {
		return saved, err
	}
	f, err := os.Open(path)
	if err != nil {
		return saved, err
	}
	defer f.Close()
	if err = json.NewDecoder(io.LimitReader(f, 16384)).Decode(&saved); err != nil {
		return saved, err
	}
	if saved.Desktop != "" && !validDesktopInstance(saved.Desktop) || saved.ID != id || !filepath.IsAbs(saved.Path) || !browserDownloadName(saved.Name) || filepath.Base(saved.Path) != saved.Name {
		return saved, errors.New("下载位置记录无效")
	}
	return saved, nil
}
func rememberDownload(profile string, saved SavedDownload, firstOnly bool) error {
	if !browserFileID.MatchString(saved.ID) || saved.Desktop != "" && !validDesktopInstance(saved.Desktop) {
		return errors.New("下载标识无效")
	}
	directory := filepath.Join(profile, "browser-downloads")
	if err := host.EnsurePrivateDir(directory); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(directory, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for attempts := 0; ; attempts++ {
		if err = lockController(lock); err == nil {
			break
		}
		if attempts >= 40 {
			return errors.New("下载位置正在更新，请重试")
		}
		time.Sleep(25 * time.Millisecond)
	}
	defer unlockController(lock)
	if previous, readErr := readSavedDownload(profile, saved.ID); readErr == nil {
		if previous.Desktop != saved.Desktop {
			return errDesktopFileExpired
		}
		if firstOnly {
			return nil
		}
	}
	saved.SavedAt = time.Now().UTC()
	return writePrivate(savedDownloadPath(profile, saved.ID), saved)
}
func (s *Server) savedBrowserDownloads(w http.ResponseWriter, r *http.Request) {
	list, err := s.registeredFileDesktops()
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	serveRegisteredDownloads(w, s.profile, func(id string) bool {
		return list.Standard && list.hasDesktop(id)
	})
}

func serveSavedDownloads(w http.ResponseWriter, profile string) {
	serveRegisteredDownloads(w, profile, nil)
}

func serveRegisteredDownloads(w http.ResponseWriter, profile string, allowed func(string) bool) {
	entries, err := os.ReadDir(filepath.Join(profile, "browser-downloads"))
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "无法读取已保存的位置", 500)
		return
	}
	records := []SavedDownload{}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) != 41 {
			continue
		}
		if saved, err := readSavedDownload(profile, name[:36]); err == nil {
			if saved.Desktop != "" && allowed != nil && !allowed(saved.Desktop) {
				continue
			}
			records = append(records, saved)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].SavedAt.After(records[j].SavedAt) })
	if len(records) > 100 {
		records = records[:100]
	}
	jsonReply(w, records)
}

// BrowserFile is called by native dialogs, which supply the chosen path. HTTP
// clients can stream known downloads but cannot supply an arbitrary host path.
func BrowserFile(configPath, action, id, destination string) (SavedDownload, error) {
	return BrowserFileForConnection(configPath, "", action, id, destination)
}

func BrowserFileForConnection(configPath, connectionID, action, id, destination string) (SavedDownload, error) {
	return browserFileForConnection(configPath, connectionID, action, id, destination, revealHostLocation)
}

func browserFileForConnection(configPath, connectionID, action, id, destination string, reveal func(string) error) (SavedDownload, error) {
	var result SavedDownload
	if !browserFileID.MatchString(id) || (action != "save" && action != "open" && action != "reveal") {
		return result, errors.New("下载操作无效")
	}
	client, err := connectController(filepath.Dir(configPath))
	if err != nil {
		return result, err
	}
	defer client.close()
	client.client.Timeout = 30 * time.Minute
	entry, _ := url.Parse(client.launch.URL)
	status, err := client.call("POST", "/api/session", map[string]string{"token": entry.Fragment}, nil)
	if err != nil || status != 200 {
		return result, errors.New("无法连接下载会话")
	}
	connection, err := client.bindConnection(connectionID)
	if err != nil {
		return result, err
	}
	if connection.Mode != "local" && connection.Mode != "remote" {
		return result, errors.New("无法核对当前文件传递连接")
	}
	profile := filepath.Dir(configPath)
	if connection.DesktopGateway && connection.Mode == "local" {
		profile = filepath.Dir(profile)
	}
	saveProfile, err := clientDownloadProfile(profile, connection)
	if err != nil {
		return result, err
	}
	var item browserDownloadInfo
	if connection.Mode == "remote" && action != "save" {
		saved, readErr := readSavedDownload(saveProfile, id)
		if readErr != nil || saved.InstanceID != connection.InstanceID {
			return result, errors.New("请先将文件另存为到本机，再显示所在位置")
		}
		result = saved
	} else {
		status, err = client.call("GET", "/api/browser/files/downloads/"+id, nil, &item)
		if err != nil || status != 200 || item.ID != id || !browserDownloadName(item.Name) {
			return result, errors.New("下载文件不可用，请确认 Cage 已解锁且下载已完成")
		}
		result = SavedDownload{ID: id, Name: item.Name, Path: item.Path, Desktop: item.Desktop}
		if connection.Mode == "remote" {
			result.Path = ""
			result.InstanceID = connection.InstanceID
		}
	}
	if action == "save" {
		if !filepath.IsAbs(destination) || !browserDownloadName(filepath.Base(destination)) {
			return result, errors.New("保存位置无效")
		}
		parent, resolveErr := filepath.EvalSymlinks(filepath.Dir(destination))
		if resolveErr != nil {
			return result, errors.New("所选保存文件夹已不可用")
		}
		destination = filepath.Join(parent, filepath.Base(destination))
		request, _ := http.NewRequest("GET", client.origin+"/api/browser/files/downloads/"+id+"/content", nil)
		request.Header.Set("Origin", client.origin)
		client.client.Timeout = 30 * time.Minute
		response, err := client.client.Do(request)
		if err != nil {
			return result, errors.New("无法读取下载文件，请重试")
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return result, errors.New("下载源文件已不可用，请从原网页重新下载")
		}
		if err = saveDownloadedStream(destination, response.Body, response.ContentLength); err != nil {
			return result, err
		}
		result.Path = destination
		result.Name = filepath.Base(destination)
		if err = rememberDownload(saveProfile, result, false); err != nil {
			return result, err
		}
	} else {
		// Browser content and file names remain untrusted even after an
		// explicit user click. Legacy "open" requests only select the file.
		if filepath.Base(result.Path) != result.Name || !filepath.IsAbs(result.Path) || !localRevealPath(result.Path) {
			return result, errors.New("下载位置无效")
		}
		file, err := openDownloadedFile(result.Path)
		if err != nil {
			return result, errors.New("文件已移动、删除或无法访问")
		}
		file.Close()
		if err = reveal(result.Path); err != nil {
			return result, err
		}
	}
	return result, nil
}

func saveDownloadedStream(destination string, source io.Reader, size int64) error {
	if existing, err := os.Lstat(destination); err == nil && !existing.Mode().IsRegular() {
		return errors.New("请选择普通文件保存位置")
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".cage-download-*.part")
	if err != nil {
		return errors.New("无法写入所选文件夹")
	}
	defer os.Remove(temporary.Name())
	count, err := io.Copy(temporary, source)
	if err == nil && size >= 0 && count != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = markDownloadedFile(temporary)
	}
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.New("保存未完成，原文件未覆盖；请检查空间或连接后重试")
	}
	if err = os.Rename(temporary.Name(), destination); err != nil {
		return errors.New("无法保存到所选位置，原文件未覆盖")
	}
	return nil
}

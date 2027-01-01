package saya

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// source is a picture, a document or a link that a game project takes after.
// Pictures and documents lie in a folder next to the project file, named after
// the project. The project file holds only what they are and what they are for.
type source struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // "image", "file" or "link"
	Name string `json:"name"`
	File string `json:"file,omitempty"`
	URL  string `json:"url,omitempty"`
	Use  string `json:"use,omitempty"`
	Note string `json:"note,omitempty"`
}

const (
	sourceLimit = 200      // for each project
	sourceBytes = 25 << 20 // for each file
)

var (
	sourceFile  = regexp.MustCompile(`^[0-9a-f]{12}\.(png|jpg|gif|webp|pdf|md|txt)$`)
	sourceTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
		".pdf": "application/pdf", ".md": "text/plain; charset=utf-8", ".txt": "text/plain; charset=utf-8"}
)

// checkSources says what is wrong with the sources that a save sends, if anything.
func checkSources(list []source) error {
	if len(list) > sourceLimit {
		return errors.New("A project keeps up to 200 pictures and sources.")
	}
	seen := map[string]bool{}
	for _, s := range list {
		if !milestoneID.MatchString(s.ID) || seen[s.ID] {
			return errors.New("Each picture or source needs its own ID. Open the project again and redo the change.")
		}
		seen[s.ID] = true
		if len(s.Name) > 1000 || len(s.Use) > 200 || len(s.Note) > 4000 || len(s.URL) > 4000 {
			return errors.New("Shorten the note or the address of this source.")
		}
		switch s.Kind {
		case "image", "file":
			if !sourceFile.MatchString(s.File) || s.URL != "" {
				return errors.New("Saya does not know this file. Add it again.")
			}
		case "link":
			u, err := url.Parse(s.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || s.File != "" {
				return errors.New("A link starts with http:// or https://.")
			}
		default:
			return errors.New("Saya does not know this kind of source.")
		}
	}
	return nil
}

// dropSources removes the files of sources that the saved project no longer
// names. Files that no saved project ever named stay, because another upload
// may just have put them there.
func dropSources(dir string, old, now gameProject) {
	keep := map[string]bool{}
	for _, s := range now.Sources {
		keep[s.File] = true
	}
	for _, s := range old.Sources {
		if sourceFile.MatchString(s.File) && !keep[s.File] {
			os.Remove(filepath.Join(dir, now.ID, s.File))
		}
	}
}

// folderName is the folder with a project's files, written with ~ so that it
// can be shared without the user's name.
func (e *Engine) folderName(id string) string {
	dir := filepath.Join(string(e.Home), "projects", id)
	if home, err := os.UserHomeDir(); err == nil && home != "/" && strings.HasPrefix(dir, home+"/") {
		return "~" + dir[len(home):]
	}
	return dir
}

// sourceKind decides by its first bytes what a file is, never by what it claims.
func sourceKind(name string, head []byte) (kind, ext string) {
	switch t := http.DetectContentType(head); {
	case t == "image/png":
		return "image", ".png"
	case t == "image/jpeg":
		return "image", ".jpg"
	case t == "image/gif":
		return "image", ".gif"
	case t == "image/webp":
		return "image", ".webp"
	case t == "application/pdf":
		return "file", ".pdf"
	case strings.HasPrefix(t, "text/"):
		// Notes may start like a web page, so here the name has a say. They
		// are only ever served as plain text.
		switch ext := strings.ToLower(filepath.Ext(name)); ext {
		case ".md", ".txt":
			return "file", ext
		}
	}
	return "", ""
}

// addSource keeps one picture or document for a project and says what it is.
// It becomes part of the project when the window saves the project with it.
func (e *Engine) addSource(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
	if e.readOnly {
		fail(w, 400, "Saya cannot save here.")
		return
	}
	for len(name) > 300 || !utf8.ValidString(name) { // never half a letter
		name = strings.ToValidUTF8(name[:min(len(name), 300)], "")
	}
	dir := filepath.Join(string(e.Home), "projects")
	e.projectMu.Lock()
	_, err := e.openProject(dir, id)
	e.projectMu.Unlock()
	if err != nil {
		fail(w, 404, "Save the project first, then add pictures.")
		return
	}
	dir = filepath.Join(dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		done(w, err)
		return
	}
	if files, _ := os.ReadDir(dir); len(files) >= 2*sourceLimit {
		fail(w, 400, "This project's folder is full. Remove pictures you no longer need.")
		return
	}
	body := http.MaxBytesReader(w, r.Body, sourceBytes)
	head := make([]byte, 512)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		fail(w, 400, "This file is empty or could not be read.")
		return
	}
	kind, ext := sourceKind(name, head[:n])
	if kind == "" {
		fail(w, 415, "Saya keeps PNG, JPEG, WebP and GIF pictures, and PDF, .txt and .md documents.")
		return
	}
	tmp, err := os.CreateTemp(dir, ".adding-")
	if err != nil {
		done(w, err)
		return
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, io.MultiReader(bytes.NewReader(head[:n]), body))
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			fail(w, 413, "This file is larger than 25 MB, the most Saya keeps for one source.")
		} else {
			done(w, err)
		}
		return
	}
	s := source{ID: newID(), Kind: kind, Name: name}
	s.File = s.ID + ext
	if err := os.Rename(tmp.Name(), filepath.Join(dir, s.File)); err != nil {
		done(w, err)
		return
	}
	syncDir(dir)
	reply(w, 200, s)
}

// showSource gives the window one picture or document of a project.
func (e *Engine) showSource(w http.ResponseWriter, r *http.Request) {
	id, file := r.PathValue("id"), r.PathValue("file")
	if !projectID.MatchString(id) || !sourceFile.MatchString(file) {
		fail(w, 404, "There is no such file.")
		return
	}
	path := filepath.Join(string(e.Home), "projects", id, file)
	if stat, err := os.Lstat(path); err != nil || !stat.Mode().IsRegular() {
		fail(w, 404, "There is no such file.")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		fail(w, 404, "There is no such file.")
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", sourceTypes[filepath.Ext(file)])
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	io.Copy(w, f)
}

// openSources shows a project's folder in the file manager.
func (e *Engine) openSources(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !projectID.MatchString(id) {
		fail(w, 404, "There is no such project.")
		return
	}
	dir := filepath.Join(string(e.Home), "projects", id)
	if _, err := os.Stat(dir); err != nil {
		fail(w, 404, "This project has no files yet.")
		return
	}
	cmd := exec.Command("xdg-open", dir)
	err := cmd.Start()
	if err == nil {
		go cmd.Wait()
	}
	done(w, err)
}

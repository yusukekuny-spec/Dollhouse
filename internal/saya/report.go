package saya

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

type reportFields map[string]any

// Only generated labels and measurements cross the export boundary.
// Never copy server URLs, user labels, commands, raw errors or chat history.
func (e *Engine) report(w http.ResponseWriter, r *http.Request) {
	s := e.Snapshot()
	h := s.Computer
	summary := fmt.Sprintf("Saya %s · %s/%s\n%d cores · %d MiB RAM available of %d\n%d models · %d startup warnings · %d jobs\n",
		Version, runtime.GOOS, runtime.GOARCH, h.Cores, h.Available, h.Memory, len(s.Models), len(s.Unfit), len(s.Jobs))
	cards, engines, models, modules := []reportFields{}, []reportFields{}, []reportFields{}, []reportFields{}
	for _, c := range h.Cards {
		summary += fmt.Sprintf("%s · %d / %d MiB free\n", c.Name, c.Free, c.Total)
		cards = append(cards, reportFields{"gpu": c.Name, "free_mib": c.Free, "total_mib": c.Total, "problem": c.Problem != ""})
	}
	for _, b := range s.Builds {
		engines = append(engines, reportFields{"build": b.ID, "installed": b.Installed, "version": e.engineVersion(b.ID)})
	}
	for i, m := range s.Models {
		row := reportFields{"index": i, "format": m.Kind, "state": m.State, "size": m.Info.Size, "error": m.Error != "", "busy": m.Busy}
		if m.Recipe != nil {
			row["context"], row["slots"] = m.Recipe.Context, m.Recipe.Slots
		}
		models = append(models, row)
	}
	for _, m := range s.Modules {
		modules = append(modules, reportFields{"state": m.Link.State, "key_configured": m.HasKey, "vram_mib": m.VRAM})
	}
	events := []reportFields{}
	for _, x := range s.Events {
		events = append(events, reportFields{"time": x.At, "kind": x.Kind, "cause": x.Cause})
	}
	checks := []reportFields{}
	for _, a := range e.checks() {
		checks = append(checks, reportFields{"time": a.At, "engine": a.Engine, "words": a.Words, "attempt": a.Attempt, "result": a.Result, "expected": a.Expected})
		summary += fmt.Sprintf("%s · %d words · attempt %d · %s\n", a.Engine, a.Words, a.Attempt, a.Result)
	}
	for _, u := range s.Unfit {
		checks = append(checks, reportFields{"time": u.At, "persistent": u.Lasting, "engine": u.Engine})
	}
	if r.URL.Query().Get("save") != "1" {
		reply(w, 200, reportFields{"summary": summary})
		return
	}
	dir := filepath.Join(string(e.Home), "reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		done(w, err)
		return
	}
	file, err := os.CreateTemp(dir, "Saya-"+time.Now().Format("20060102-150405")+"-*.zip")
	if err != nil {
		done(w, err)
		return
	}
	z := zip.NewWriter(file)
	now := time.Now()
	header, err := z.CreateHeader(&zip.FileHeader{Name: "SUMMARY.md", Method: zip.Deflate, Modified: now})
	if err == nil {
		_, err = fmt.Fprint(header, summary)
	}
	for name, value := range (reportFields{
		"hardware.json": reportFields{"cpu": h.Processor, "cards": cards, "disk_free": h.DiskFree},
		"engines.json":  engines, "models.json": models, "modules.json": modules,
		"validation.json": checks, "saya.log": events, "inference.log": reportFields{"memory_mib": h.Models, "leased_mib": h.Leased, "jobs": len(s.Jobs)},
	}) {
		if err != nil {
			break
		}
		entry, createErr := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		err = createErr
		if err == nil {
			err = json.NewEncoder(entry).Encode(value)
		}
	}
	err = errors.Join(err, z.Close(), file.Sync(), file.Close())
	if err != nil {
		os.Remove(file.Name())
		done(w, err)
		return
	}
	reply(w, 200, reportFields{"file": file.Name()})
}

func (e *Engine) reportFolder(w http.ResponseWriter, r *http.Request) {
	dir := e.Home.Logs()
	if r.URL.Query().Get("reports") == "1" {
		dir = filepath.Join(string(e.Home), "reports")
	}
	done(w, exec.Command("xdg-open", dir).Run())
}

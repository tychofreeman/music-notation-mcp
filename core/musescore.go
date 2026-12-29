package core

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FindMuseScore returns the path of the MuseScore program. Version 3 wins when
// 4 is also installed, because MuseScore 3 can't open files saved by 4.
func FindMuseScore() (string, error) {
	if exe := os.Getenv("MUSESCORE"); exe != "" {
		return exe, nil
	}
	for _, name := range []string{"mscore3", "musescore3", "MuseScore3", "mscore", "musescore",
		"mscore4portable", "MuseScore4"} {
		if exe, err := exec.LookPath(name); err == nil {
			return exe, nil
		}
	}
	for _, exe := range []string{
		"/Applications/MuseScore 3.app/Contents/MacOS/mscore",
		`C:\Program Files\MuseScore 3\bin\MuseScore3.exe`,
		`C:\Program Files (x86)\MuseScore 3\bin\MuseScore3.exe`,
		"/Applications/MuseScore 4.app/Contents/MacOS/mscore",
		`C:\Program Files\MuseScore 4\bin\MuseScore4.exe`,
	} {
		if exists(exe) {
			return exe, nil
		}
	}
	return "", scoreErrorf("MuseScore not found. Install it, or set the MUSESCORE " +
		"environment variable to its executable. You can still write .musicxml without it.")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// runMuseScore returns what MuseScore printed. Its stdin stays empty, because
// the MCP server's own stdin carries the protocol.
func runMuseScore(args ...string) (string, error) {
	exe, err := FindMuseScore()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.WaitDelay = 5 * time.Second
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" &&
		os.Getenv("QT_QPA_PLATFORM") == "" {
		cmd.Env = append(os.Environ(), "QT_QPA_PLATFORM=offscreen")
	}
	out, err := cmd.CombinedOutput()
	var failed *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", scoreErrorf("MuseScore didn't finish within 3 minutes")
	case errors.As(err, &failed):
		return "", conversionFailed(out)
	case err != nil:
		return "", scoreErrorf("can't run MuseScore at %s: %v", exe, err)
	}
	return string(out), nil
}

func conversionFailed(output []byte) error {
	const most = 1500
	return scoreErrorf("MuseScore couldn't convert the file:\n%s",
		strings.ToValidUTF8(string(output[max(0, len(output)-most):]), ""))
}

// checkOutput refuses a path that can't be written, or that would replace a
// file without force.
func checkOutput(path string, force bool) error {
	dir := filepath.Dir(path)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return scoreErrorf("no such folder: %s", dir)
	}
	if exists(path) && !force {
		return alreadyExists(path)
	}
	return nil
}

func alreadyExists(path string) error {
	return scoreErrorf("%s already exists and may hold your own edits. "+
		"Choose another name, or ask for it to be replaced.", path)
}

// save writes a finished file. With force it replaces an existing one in a
// single step, so a failure leaves the old file whole.
func save(path string, data []byte, force bool) error {
	if err := checkOutput(path, force); err != nil {
		return err
	}
	target := path
	if force {
		target = fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) && !force {
		return alreadyExists(path) // it appeared since checkOutput
	}
	if err != nil {
		return scoreErrorf("can't write %s: %v", path, err)
	}
	_, err = f.Write(data)
	err = cmp.Or(err, f.Close())
	if err == nil && force {
		err = os.Rename(target, path)
	}
	if err != nil {
		os.Remove(target)
		return scoreErrorf("can't write %s: %v", path, err)
	}
	return nil
}

// Convert has MuseScore convert between any two formats it supports. It
// returns the files made: PNG and SVG export makes one per page.
func Convert(src, dst string, force bool, options ...string) ([]string, error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return nil, scoreErrorf("no such file: %s", src)
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return nil, scoreErrorf("input and output are the same file")
	}
	if err := checkOutput(dst, force); err != nil {
		return nil, err
	}

	// Export to a scratch folder so a failure never damages an existing file.
	tmp, err := os.MkdirTemp("", "musetool")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	args := append(slices.Clone(options), "-o", filepath.Join(tmp, filepath.Base(dst)), src)
	output, err := runMuseScore(args...)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, conversionFailed([]byte(output))
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { // page-2 before page-10
		return cmp.Or(len(a.Name())-len(b.Name()), strings.Compare(a.Name(), b.Name()))
	})
	var made []string
	for _, e := range entries {
		target := filepath.Join(filepath.Dir(dst), e.Name())
		if err := checkOutput(target, force); err != nil {
			return nil, err
		}
		made = append(made, target)
	}
	for i, e := range entries {
		data, err := os.ReadFile(filepath.Join(tmp, e.Name()))
		if err != nil {
			return nil, err
		}
		if err := save(made[i], data, force); err != nil {
			return nil, err
		}
	}
	return made, nil
}

// Preview returns every page of a score as a PNG image.
func Preview(src string) ([][]byte, error) {
	const dpi = 100
	tmp, err := os.MkdirTemp("", "musetool")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	files, err := Convert(src, filepath.Join(tmp, "page.png"), false, "-r", strconv.Itoa(dpi))
	if err != nil {
		return nil, err
	}
	var pages [][]byte
	for _, f := range files {
		page, err := onWhite(f)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
	}
	return pages, nil
}

// onWhite fills in the background of a page. MuseScore exports black on
// transparent, which is unreadable on black.
func onWhite(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	page, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	out := image.NewGray(page.Bounds())
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), page, page.Bounds().Min, draw.Over)
	var b bytes.Buffer
	err = png.Encode(&b, out)
	return b.Bytes(), err
}

// Create builds a .mscz or .musicxml file from a JSON description. It leaves
// an existing file alone unless force is set.
func Create(description []byte, out string, force bool) error {
	ext := filepath.Ext(out)
	if ext != ".mscz" && ext != ".musicxml" {
		return scoreErrorf("output must end in .mscz or .musicxml")
	}
	if err := checkOutput(out, force); err != nil {
		return err
	}
	score, err := Parse(description)
	if err != nil {
		return err
	}
	if ext == ".musicxml" {
		return save(out, score.MusicXML(), force)
	}
	tmp, err := os.MkdirTemp("", "musetool")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	xml := filepath.Join(tmp, "score.musicxml")
	if err := os.WriteFile(xml, score.MusicXML(), 0o600); err != nil {
		return err
	}
	ready, err := score.finish(xml)
	if err != nil {
		return err
	}
	_, err = Convert(ready, out, force)
	return err
}

// finish does what MusicXML has no way to ask for: it puts notes on the
// strings chosen for them, and links each standard staff to its tablature, so
// that changing a note in one changes it in the other. It returns the file to
// go on with: the same one if there is no tablature.
func (s *Score) finish(xml string) (string, error) {
	if !slices.ContainsFunc(s.Parts, func(p Part) bool { return p.hasTab }) {
		return xml, nil
	}
	path := filepath.Join(filepath.Dir(xml), "unfinished.mscx")
	if _, err := Convert(xml, path, false); err != nil {
		return "", err
	}
	f, err := openScore(path)
	if err != nil {
		return "", err
	}
	parts := f.parts()
	if len(parts) != len(s.Parts) {
		return "", scoreErrorf("MuseScore made %d parts out of %d", len(parts), len(s.Parts))
	}
	var changes []change
	for i, p := range s.Parts {
		for j, staff := range p.Staves {
			if staff.Tab == nil {
				continue
			}
			music, err := f.readMusic(parts[i], j+1)
			if err != nil {
				return "", err
			}
			changes = append(changes, music.putOnStrings(staff)...)
		}
		if p.Linked {
			main, tab := parts[i].staves[0], parts[i].staves[1]
			for _, pair := range [][2]*node{{main, tab}, {tab, main}} {
				at := pair[0].start + strings.Index(f.raw(pair[0]), ">") + 1
				changes = append(changes, change{at, at, "<linkedTo>" + pair[1].attr("id") + "</linkedTo>"})
			}
		}
	}
	if f, err = f.changed(changes); err != nil {
		return "", err
	}
	for i, p := range s.Parts {
		if !p.Linked {
			continue
		}
		copies, err := f.copies(f.parts()[i], 1)
		if err != nil {
			return "", err
		}
		measures := map[int]bool{}
		for j, m := range copies[0].old.measures {
			if m.notes() != copies[1].old.measures[j].notes() {
				return "", scoreErrorf("couldn't link the tablature: MuseScore read its notes differently from the standard staff")
			}
			measures[j] = true
		}
		if f, err = f.joinCopies([][]*staffCopy{copies}, measures); err != nil {
			return "", err
		}
	}
	if f, err = f.writeLinks(); err != nil {
		return "", err
	}
	path = filepath.Join(filepath.Dir(xml), "score.mscx")
	return path, os.WriteFile(path, f.mscx, 0o600)
}

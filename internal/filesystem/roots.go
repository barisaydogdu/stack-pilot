package filesystem

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	ErrDenied  = errors.New("Directory outside permitted project roots or access denied")
	ErrMissing = errors.New("Directory not found or unavailable")
	ErrPath    = errors.New("Enter an absolute directory path")
)

type Roots struct{ paths []string }

func New(home string, extra ...string) (Roots, error) {
	roots := Roots{}
	for i, path := range append([]string{home}, extra...) {
		if !filepath.IsAbs(path) {
			return Roots{}, ErrPath
		}
		p, err := filepath.EvalSymlinks(path)
		if err != nil {
			// A missing removable project volume must not strand saved workspaces.
			if i > 0 && (errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission)) {
				continue
			}
			return Roots{}, ErrMissing
		}
		if p == "/" || sensitive(p) {
			return Roots{}, ErrDenied
		}
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			return Roots{}, ErrMissing
		}
		if !slices.Contains(roots.paths, p) {
			roots.paths = append(roots.paths, p)
		}
	}
	return roots, nil
}

// Home is the first permitted root.
func (roots Roots) Home() string { return roots.paths[0] }

func sensitive(p string) bool {
	for _, d := range []string{"/proc", "/sys", "/dev", "/etc", "/boot", "/run"} {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case ".ssh", ".gnupg", ".aws", ".kube", ".password-store", ".pki":
			return true
		}
	}
	return false
}

func (roots Roots) permitted(p string) bool {
	if sensitive(p) {
		return false
	}
	for _, base := range roots.paths {
		if p == base || strings.HasPrefix(p, base+"/") {
			return true
		}
	}
	return false
}

// Open a descriptor under a configured root, even if a symlink changes after validation.
func (roots Roots) Open(path string) (*os.Root, string, error) {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return nil, "", ErrPath
	}
	if !roots.permitted(filepath.Clean(path)) {
		return nil, "", ErrDenied
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, "", ErrDenied
		}
		return nil, "", ErrMissing
	}
	if !roots.permitted(p) {
		return nil, "", ErrDenied
	}
	// Open each canonical component without following links, including the root itself.
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", ErrDenied
	}
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		next, e := unix.Openat(fd, part, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if e != nil {
			return nil, "", ErrDenied
		}
		fd = next
	}
	defer unix.Close(fd)
	if unix.Faccessat(fd, ".", unix.R_OK|unix.X_OK, 0) != nil {
		return nil, "", ErrDenied
	}
	root, err := os.OpenRoot("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil {
		return nil, "", ErrDenied
	}
	return root, p, nil
}

type Directory struct {
	Name string `json:"name"`
	Path string `json:"path"`
}
type Listing struct {
	Path        string      `json:"path"`
	Home        string      `json:"home"`
	Parent      string      `json:"parent"`
	Roots       []string    `json:"roots"`
	Directories []Directory `json:"directories"`
}

func (roots Roots) List(path string, hidden bool) (Listing, error) {
	if path == "" {
		path = roots.paths[0]
	}
	root, p, err := roots.Open(path)
	if err != nil {
		return Listing{}, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return Listing{}, ErrDenied
	}
	result := Listing{Path: p, Home: roots.paths[0], Roots: roots.paths, Directories: []Directory{}}
	if parent := filepath.Dir(p); roots.permitted(parent) {
		result.Parent = parent
	}
	for _, e := range entries {
		name := e.Name()
		if !hidden && strings.HasPrefix(name, ".") {
			continue
		}
		child := filepath.Join(p, name)
		if !roots.permitted(child) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			linked, canonical, err := roots.Open(child)
			if err != nil {
				continue
			}
			linked.Close()
			child = canonical
		} else if !e.IsDir() {
			continue
		}
		result.Directories = append(result.Directories, Directory{name, child})
	}
	return result, nil
}

func ValidReference(name string) bool {
	return fs.ValidPath(name) && name != "." && !sensitive(name) && !strings.ContainsAny(name, "\x00\r\n")
}

func Exists(root *os.Root, name string) bool {
	if root == nil || !ValidReference(name) {
		return false
	}
	info, err := root.Lstat(name)
	return err == nil && info.Mode().IsRegular()
}

var (
	ErrFileMissing = errors.New("File not found")
	ErrFileDenied  = errors.New("File is outside the project directory, not a regular file or not readable")
	ErrFileSize    = errors.New("File is too large")
)

// ReadFile returns a bounded regular file below directory. A link may stay
// inside the directory but never leaves it or reaches a sensitive path.
func (roots Roots) ReadFile(directory, name string, limit int64) ([]byte, error) {
	if !ValidReference(name) {
		return nil, ErrFileDenied
	}
	root, _, err := roots.Open(directory)
	if err != nil {
		return nil, ErrFileDenied
	}
	defer root.Close()
	// O_NONBLOCK keeps a named pipe from blocking the open.
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrFileMissing
	}
	if err != nil {
		return nil, ErrFileDenied
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrFileDenied
	}
	actual, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
	if err != nil || !roots.permitted(actual) {
		return nil, ErrFileDenied
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, ErrFileDenied
	}
	if int64(len(data)) > limit {
		return nil, ErrFileSize
	}
	return data, nil
}

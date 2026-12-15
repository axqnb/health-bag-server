package diagnosis

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type Frontend struct {
	dir string
}

func LoadFrontend(dir string) (*Frontend, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("无法打开前端目录 %q，请先在 frontend 运行 npm run build：%w", dir, err)
	}
	frontend := &Frontend{dir: root}
	if _, ok := frontend.file("index.html"); !ok {
		return nil, fmt.Errorf("前端目录 %q 缺少可用的 index.html", dir)
	}
	return frontend, nil
}

func (f *Frontend) file(name string) (string, bool) {
	if !filepath.IsLocal(name) {
		return "", false
	}
	path, err := filepath.EvalSymlinks(filepath.Join(f.dir, name))
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(f.dir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	info, err := os.Stat(path)
	return path, err == nil && info.Mode().IsRegular()
}

func (f *Frontend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	path, ok := f.file(filepath.FromSlash(name))
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, path)
}

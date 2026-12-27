package localplugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"go/build"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// 开发索引只记录能否编入宿主。发布、装配和运行时均从插件本身读取完整声明。
type developmentIndex struct {
	Runtime plugin.RuntimeKind `json:"runtime"`
	Digest  string             `json:"digest"`
}

const indexPath = ".cache/sparq/local.json"

// SaveIndex 只在明确生成或构建后写入。新建插件可直接使用模板写入的运行方式。
func SaveIndex(dir string, mode plugin.RuntimeKind) error {
	digest, err := sourceDigest(dir)
	if err != nil {
		return fmt.Errorf("计算插件 %s 发现索引失败: %w", dir, err)
	}
	output := filepath.Join(dir, indexPath)
	content, err := json.Marshal(developmentIndex{Runtime: mode, Digest: digest})
	if err != nil {
		return err
	}
	if data, err := os.ReadFile(output); err == nil && slices.Equal(data, content) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	// 发现进程可能同时读取索引。仅在完整写入后替换旧文件，失败时保留上次可用的内容。
	temp, err := os.CreateTemp(filepath.Dir(output), ".local-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(content); err != nil {
		_ = temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), output)
}

// IndexedRuntime 只返回参与上一次组合的源码仍然有效时记录的运行方式。
func IndexedRuntime(dir string) (plugin.RuntimeKind, error) {
	data, err := os.ReadFile(filepath.Join(dir, indexPath))
	var index developmentIndex
	if err == nil && json.Unmarshal(data, &index, json.RejectUnknownMembers(true)) == nil && (index.Runtime == plugin.RuntimeLocal || index.Runtime == plugin.RuntimeBoth || index.Runtime == plugin.RuntimeRemote) {
		digest, err := sourceDigest(dir)
		if err != nil {
			return "", err
		}
		if digest == index.Digest {
			return index.Runtime, nil
		}
	}
	return "", fmt.Errorf("插件 %s 的开发索引缺失或已过期，请运行 st manifest generate %q", filepath.Base(dir), filepath.Join(dir, manifest.DefaultFileName))
}

// 只读取源码和嵌入文件，不执行插件或调用 go run。通过 import 跟踪参与 Compose 的本地包，
// 让工作区中的共享契约修改也能使索引失效，避免扫描无关插件或 node_modules。
func sourceDigest(dir string) (string, error) {
	h := sha256.New()
	fmt.Fprintln(h, runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, rel := range []string{manifest.DefaultFileName, manifest.FrontendFileName, "frontend/artifact.json", "frontend/entry-artifact.json", "go.mod", "go.sum"} {
		if err := digestFile(h, filepath.Join(dir, rel)); err != nil {
			return "", err
		}
	}
	modules := map[string]string{}
	work := os.Getenv("GOWORK")
	if work == "" || work == "auto" {
		for d := dir; ; d = filepath.Dir(d) {
			if exists(filepath.Join(d, "go.work")) {
				work = filepath.Join(d, "go.work")
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if work != "" && work != "auto" && work != "off" {
		if err := digestFile(h, work); err != nil {
			return "", err
		}
		dirs, err := readGoWorkFile(work)
		if err != nil {
			return "", err
		}
		for _, d := range dirs {
			module, err := readModule(filepath.Join(d, "go.mod"))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			modules[module] = d
		}
	}
	name, err := readModule(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", err
	}
	modules[name] = dir
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(path string) error {
		if visited[path] {
			return nil
		}
		visited[path] = true
		prefix := path
		for prefix != "." && prefix != "/" {
			if root, ok := modules[prefix]; ok {
				if err := digestFile(h, filepath.Join(root, "go.mod")); err != nil {
					return err
				}
				packageDir := filepath.Join(root, strings.TrimPrefix(path, prefix))
				pkg, err := build.Default.ImportDir(packageDir, build.ImportComment)
				if err != nil {
					return fmt.Errorf("读取 %s 的组合依赖 %s 失败: %w", dir, path, err)
				}
				for _, file := range append(pkg.GoFiles, pkg.CgoFiles...) {
					if err := digestFile(h, filepath.Join(packageDir, file)); err != nil {
						return err
					}
				}
				for _, pattern := range pkg.EmbedPatterns {
					pattern = strings.TrimPrefix(pattern, "all:")
					if !fs.ValidPath(pattern) {
						return fmt.Errorf("无效的嵌入路径 %s", pattern)
					}
					matches, err := filepath.Glob(filepath.Join(packageDir, pattern))
					if err != nil {
						return err
					}
					for _, file := range matches {
						err := filepath.WalkDir(file, func(p string, f fs.DirEntry, err error) error {
							if err != nil || !f.Type().IsRegular() {
								return err
							}
							return digestFile(h, p)
						})
						if err != nil {
							return err
						}
					}
				}
				for _, dep := range pkg.Imports {
					if err := visit(dep); err != nil {
						return err
					}
				}
				break
			}
			prefix = filepath.ToSlash(filepath.Dir(prefix))
		}
		return nil
	}
	if err := visit(name + "/manifest"); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func digestFile(h hash.Hash, path string) error {
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("索引输入必须是普通文件: %s", path)
	}
	fmt.Fprintf(h, "%d:%s%d:", len(path), path, info.Size())
	_, err = io.Copy(h, file)
	return err
}

package buildpipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zane-xin/sparq-tool/internal/artifact/checksum"
	"github.com/zane-xin/sparq-tool/internal/plugin/sourcepack"
)

// SourceFingerprint 供构建对账和发布缓存共用。目录外的本地依赖只参与摘要，不加入插件源码包。
// 宿主平台导出清单和构建默认 Runner，跨平台发布还需覆盖各目标平台独有的导入和嵌入文件。
func SourceFingerprint(ctx context.Context, root string, targets ...Platform) (sourcepack.FingerprintResult, error) {
	if err := validatePlatforms(targets); err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	source, err := sourcepack.Fingerprint(root)
	if err != nil || !regularFile(filepath.Join(root, "go.mod")) {
		return source, err
	}
	config, err := loadConfig(root)
	if err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	item, err := manifestForPlatformBuild(root)
	if err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	entry, err := resolveRelative(root, defaultValue(strings.TrimSpace(config.Go.RemoteEntry), "cmd/"+item.Code), "go.remote_entry")
	if err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	module, err := readModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	files := make(map[string]string)
	packages := []string{"."}
	tags := strings.TrimSpace(config.Go.Tags)
	hasRunner := enabled(config.Go.Enabled, true) && directory(entry)
	runner := "./" + filepath.ToSlash(mustRelative(root, entry))
	if hasRunner && tags == "" {
		packages = append(packages, runner)
	}
	if err := collectLocalInputs(ctx, root, module, files, Platform{}, "", packages...); err != nil {
		return sourcepack.FingerprintResult{}, err
	}
	if hasRunner {
		if tags != "" {
			targets = append([]Platform{{}}, targets...)
		}
		for _, target := range targets {
			if err := collectLocalInputs(ctx, root, module, files, target, tags, runner); err != nil {
				return sourcepack.FingerprintResult{}, err
			}
		}
	}
	if len(files) == 0 {
		return source, nil
	}
	h := sha256.New()
	fmt.Fprintln(h, source.SHA256)
	for _, relative := range slices.Sorted(maps.Keys(files)) {
		sum, err := checksum.FileSHA256(files[relative])
		if err != nil {
			return sourcepack.FingerprintResult{}, fmt.Errorf("计算插件依赖 %s 摘要失败: %w", relative, err)
		}
		fmt.Fprintf(h, "%q %s\n", relative, sum)
	}
	source.SHA256 = hex.EncodeToString(h.Sum(nil))
	source.FileCount += len(files)
	return source, nil
}

// go list 按编译条件解析实际依赖。只读取工作区和本地替换模块中的构建输入，
// 不递归扫描依赖目录，也不执行依赖包或插件的初始化代码。
func collectLocalInputs(ctx context.Context, root, module string, files map[string]string, target Platform, tags string, packages ...string) error {
	args := []string{"list", "-deps", "-buildvcs=false", "-json=Dir,ImportPath,Module,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles,SwigFiles,SwigCXXFiles,SysoFiles,EmbedFiles"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	cmd := exec.CommandContext(ctx, "go", append(args, packages...)...)
	cmd.Dir = root
	if target.OS != "" {
		cmd.Env = withPlatformEnvironment(os.Environ(), target)
	}
	body, err := cmd.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			return commandError("解析插件本地 Go 依赖失败", failure.Stderr, err)
		}
		return fmt.Errorf("解析插件本地 Go 依赖失败: %w", err)
	}
	decoder := jsontext.NewDecoder(bytes.NewReader(body))
	for {
		var pkg struct {
			Dir, ImportPath string
			Module          *struct {
				Path, GoMod string
				Main        bool
				Replace     *struct{ Version string }
			}
			GoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles, SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles []string
		}
		if err := json.UnmarshalDecode(decoder, &pkg); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("解析 go list 依赖信息失败: %w", err)
		}
		mod := pkg.Module
		if mod == nil || mod.Path == module || !mod.Main && (mod.Replace == nil || mod.Replace.Version != "") {
			continue
		}
		if mod.GoMod != "" {
			files[mod.Path+"/go.mod"] = mod.GoMod
		}
		for _, group := range [][]string{pkg.GoFiles, pkg.CgoFiles, pkg.CFiles, pkg.CXXFiles, pkg.MFiles, pkg.HFiles, pkg.FFiles, pkg.SFiles, pkg.SwigFiles, pkg.SwigCXXFiles, pkg.SysoFiles, pkg.EmbedFiles} {
			for _, name := range group {
				files[pkg.ImportPath+"/"+filepath.ToSlash(name)] = filepath.Join(pkg.Dir, name)
			}
		}
	}
}

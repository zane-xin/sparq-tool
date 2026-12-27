package buildpipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/artifact/checksum"
)

// 构建摘要只用于本机打包对账，不能作为运行时的插件身份，也不随制品分发。
// 矩阵构建追加目标文件时，仍须核对先前导出的清单和本次构建源码。
type buildDigests struct {
	Source   string            `json:"source"`
	Manifest string            `json:"manifest"`
	Binaries map[string]string `json:"binaries"`
	Targets  []Platform        `json:"targets,omitempty"`
}

func buildInputs(ctx context.Context, root string, body []byte, targets []Platform) (buildDigests, error) {
	source, err := SourceFingerprint(ctx, root, targets...)
	if err != nil {
		return buildDigests{}, err
	}
	sum := sha256.Sum256(body)
	return buildDigests{Source: source.SHA256, Manifest: hex.EncodeToString(sum[:]), Binaries: map[string]string{}, Targets: targets}, nil
}

func readBuildInputs(ctx context.Context, root string, body []byte) (buildDigests, error) {
	previous, err := os.ReadFile(filepath.Join(root, "release", "build.json"))
	if err != nil {
		return buildDigests{}, fmt.Errorf("读取构建摘要失败，请运行 st plugin build --target all: %w", err)
	}
	var digest buildDigests
	if err := json.Unmarshal(previous, &digest, json.RejectUnknownMembers(true)); err != nil {
		return buildDigests{}, err
	}
	current, err := buildInputs(ctx, root, body, digest.Targets)
	if err != nil {
		return buildDigests{}, err
	}
	if current.Source != digest.Source || current.Manifest != digest.Manifest || digest.Binaries == nil {
		return buildDigests{}, fmt.Errorf("插件源码或清单与本次构建不一致，请重新运行 st plugin build --target all")
	}
	return digest, nil
}

// RecordBuild 记录构建器实际生成的 Runner，避免同版本包误用旧文件或其他平台的二进制。
func RecordBuild(ctx context.Context, root string, result Result, platforms []PlatformBinary) error {
	if result.ManifestPath == "" && len(platforms) == 0 {
		return nil
	}
	root, err := filepath.Abs(defaultValue(root, "."))
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(root, "release", "manifest.json")
	body, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var digest buildDigests
	if result.ManifestPath == "" {
		digest, err = readBuildInputs(ctx, root, body)
		if err != nil {
			return err
		}
	}
	targets := digest.Targets
	for _, binary := range platforms {
		if binary.Platform.OS != "" && !slices.Contains(targets, binary.Platform) {
			targets = append(targets, binary.Platform)
		}
	}
	previous := digest.Binaries
	digest, err = buildInputs(ctx, root, body, targets)
	if err != nil {
		return err
	}
	maps.Copy(digest.Binaries, previous)
	if result.BinaryPath != "" {
		platforms = append(platforms, PlatformBinary{Path: result.BinaryPath})
	}
	for _, binary := range platforms {
		relative, err := filepath.Rel(root, binary.Path)
		if err != nil {
			return err
		}
		value, err := checksum.FileSHA256(binary.Path)
		if err != nil {
			return err
		}
		digest.Binaries[filepath.ToSlash(relative)] = value
	}
	encoded, err := json.Marshal(digest, json.Deterministic(true))
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(root, "release", "build.json"), encoded)
}

// VerifyBuild 以打包将实际复制的文件为准。前端文件列表连同摘要须完全一致，新增或删除文件也会使清单过期。
func VerifyBuild(ctx context.Context, root string, body []byte, value plugin.Manifest, backend, frontend string) error {
	digest, err := readBuildInputs(ctx, root, body)
	if err != nil {
		return err
	}
	if backend != "" {
		relative, err := filepath.Rel(root, backend)
		if err != nil {
			return err
		}
		actual, err := checksum.FileSHA256(backend)
		if err != nil {
			return err
		}
		if digest.Binaries[filepath.ToSlash(relative)] != actual {
			return fmt.Errorf("后端文件 %s 与本次构建不一致，请重新构建", backend)
		}
	} else if value.Runtime == plugin.RuntimeRemote || value.Runtime == plugin.RuntimeBoth {
		return fmt.Errorf("插件 %s 缺少本次构建的 Remote Runner", value.Code)
	}
	if value.Frontend == nil {
		if frontend != "" {
			return fmt.Errorf("清单未声明前端，不能附带已有前端产物 %s", frontend)
		}
		return nil
	}
	if frontend == "" || value.Frontend.Artifact == nil {
		return fmt.Errorf("插件 %s 缺少本次前端构建产物", value.Code)
	}
	files, err := digestFrontendRootFiles(frontend)
	if err != nil {
		return err
	}
	if !maps.Equal(files, value.Frontend.Artifact.Files) {
		return fmt.Errorf("前端文件与本次构建清单不一致，请重新构建")
	}
	return nil
}

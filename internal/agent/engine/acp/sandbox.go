package acp

import (
	"fmt"
	"os"
	"path/filepath"

	fsguard "github.com/oagentkit/guardx/sandbox"
	"github.com/oekit/pkg/errors"
)

// errEmptyPath 路径为空。
var errEmptyPath = errors.New("path 不能为空")

// sandbox 是外部 agent 的**文件系统边界**:一个根目录 + 一套判定。
//
// 判定收敛到 guardx/sandbox.FSFence(路径围栏五坑的单源实现:文本 ".." 段
// 拒判、目标不存在的降级解析、root 归一、cwd 语义、包含关系在解析之后判
// ——逐条见其包注释)。本文件只保留**错误文案映射**:外部 agent 收到的仍是
// 中文越界提示,落地路径与判定全部来自围栏,不再维护第二份手写判定。
//
// fs/* 与 terminal/* 共用同一份边界(各写一套必然会漂移——本仓历史上
// terminal 的 cwd 就曾直接用 agent 给的)。
type sandbox struct {
	// root 允许访问的根目录(FSFence 归一后的真实形态)。
	root  string
	fence *fsguard.FSFence
}

// newSandbox 构造沙箱(root 归一在 FSFence 构造期完成,fail-fast)。
func newSandbox(root string) (*sandbox, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, errors.Wrap(err, "解析工作目录失败")
	}
	f, err := fsguard.NewFSFence(abs)
	if err != nil {
		return nil, errors.Wrap(err, "解析工作目录失败")
	}
	return &sandbox{root: f.Root(), fence: f}, nil
}

// fenceErr 把围栏哨兵错误映射为对外文案(越界与「判不了」统一按越界拒)。
func (s *sandbox) fenceErr(err error, path string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fsguard.ErrFenceOutside) || errors.Is(err, fsguard.ErrFenceInvalid) {
		return errors.New(fmt.Sprintf("路径越界(只允许访问 %s 内的文件): %s", s.root, path))
	}
	return errors.Wrap(err, "解析路径失败")
}

// inside 校验路径在沙箱根内(包含判定;解除符号链接后比较)。
func (s *sandbox) inside(path string) error {
	_, err := s.fence.Resolve(path)
	return s.fenceErr(err, path)
}

// resolve 解析并校验路径:必须在沙箱根内(**含符号链接**)。
// 返回落地路径——对文件系统的实际操作必须使用它(见 FSFence TOCTOU 边界)。
func (s *sandbox) resolve(path string) (string, error) {
	if path == "" {
		return "", errEmptyPath
	}
	real, err := s.fence.Resolve(path)
	if err != nil {
		return "", s.fenceErr(err, path)
	}
	return real, nil
}

// resolveCwd 解析 agent 指定的工作目录:必须在沙箱根内。
//
// FSFence 的 Resolve 对不存在目标走「最深祖先 + 文本尾段」降级(写新文件
// 场景);cwd 要立刻被 exec 使用,**不存在/不可读/不是目录一律拒**(保留
// 旧语义,避免把「起不来」推迟成 exec 期的模糊错误)。
func (s *sandbox) resolveCwd(cwd string) (string, error) {
	if cwd == "" {
		return s.root, nil
	}
	real, err := s.fence.Resolve(cwd)
	if err != nil {
		if errors.Is(err, fsguard.ErrFenceOutside) || errors.Is(err, fsguard.ErrFenceInvalid) {
			return "", s.fenceErr(err, cwd)
		}
		return "", errors.Wrap(err, fmt.Sprintf("工作目录不可用(%s)", cwd))
	}
	fi, serr := os.Stat(real)
	if serr != nil {
		return "", errors.Wrap(serr, fmt.Sprintf("工作目录不可用(%s)", cwd))
	}
	if !fi.IsDir() {
		return "", errors.New(fmt.Sprintf("工作目录不可用(%s)", cwd))
	}
	return real, nil
}

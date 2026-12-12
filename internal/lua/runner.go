package lua

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"
)

const defaultLuaTimeout = 10 * time.Second

type PolicyResult struct {
	Passed  bool
	Message string
	File    string
	Line    int
}

type Runner struct {
	workDir string
}

func NewRunner(workDir string) *Runner {
	return &Runner{workDir: workDir}
}

func newSandboxedState(ctx context.Context) *lua.LState {
	L := lua.NewState(lua.Options{SkipOpenLibs: true})
	for _, pair := range []struct {
		name string
		fn   lua.LGFunction
	}{
		{lua.BaseLibName, lua.OpenBase},
		{lua.TabLibName, lua.OpenTable},
		{lua.StringLibName, lua.OpenString},
		{lua.MathLibName, lua.OpenMath},
	} {
		L.Push(L.NewFunction(pair.fn))
		L.Push(lua.LString(pair.name))
		L.Call(1, 0)
	}
	L.SetContext(ctx)
	return L
}

func (r *Runner) resolveSafePath(rel string) (string, error) {
	absWorkDir, err := filepath.Abs(r.workDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absWorkDir, rel)
	absTarget, err := filepath.Abs(joined)
	if err != nil {
		return "", err
	}
	relPath, err := filepath.Rel(absWorkDir, absTarget)
	if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workdir: %s", rel)
	}
	return absTarget, nil
}

func (r *Runner) RunPolicy(scriptPath string, files []string) ([]PolicyResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultLuaTimeout)
	defer cancel()

	L := newSandboxedState(ctx)
	defer L.Close()

	var results []PolicyResult

	L.SetGlobal("block", L.NewFunction(func(L *lua.LState) int {
		msg := L.OptString(1, "Policy violation")
		file := L.OptString(2, "")
		results = append(results, PolicyResult{
			Passed:  false,
			Message: msg,
			File:    file,
		})
		return 0
	}))

	L.SetGlobal("pass", L.NewFunction(func(L *lua.LState) int {
		return 0
	}))

	L.SetGlobal("read_file", L.NewFunction(func(L *lua.LState) int {
		path := L.CheckString(1)
		fullPath, err := r.resolveSafePath(path)
		if err != nil {
			L.Push(lua.LNil)
			L.Push(lua.LString(err.Error()))
			return 2
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			L.Push(lua.LNil)
			L.Push(lua.LString(err.Error()))
			return 2
		}
		L.Push(lua.LString(string(data)))
		return 1
	}))

	L.SetGlobal("match", L.NewFunction(func(L *lua.LState) int {
		str := L.CheckString(1)
		pattern := L.CheckString(2)
		matched, err := filepath.Match(pattern, str)
		if err != nil {
			L.Push(lua.LBool(false))
			return 1
		}
		L.Push(lua.LBool(matched))
		return 1
	}))

	filesTable := L.NewTable()
	for _, f := range files {
		filesTable.Append(lua.LString(f))
	}
	L.SetGlobal("files", filesTable)
	L.SetGlobal("workdir", lua.LString(r.workDir))

	if err := L.DoFile(scriptPath); err != nil {
		return nil, fmt.Errorf("lua script error: %w", err)
	}

	checkFn := L.GetGlobal("check")
	if checkFn.Type() == lua.LTFunction {
		for _, file := range files {
			safePath, pathErr := r.resolveSafePath(file)
			var content []byte
			if pathErr == nil {
				if data, err := os.ReadFile(safePath); err == nil {
					content = data
				}
			}

			if err := L.CallByParam(lua.P{
				Fn:      checkFn,
				NRet:    2,
				Protect: true,
			}, lua.LString(file), lua.LString(string(content))); err != nil {
				return nil, err
			}

			passed := L.ToBool(-2)
			msg := L.ToString(-1)
			L.Pop(2)

			if !passed {
				results = append(results, PolicyResult{
					Passed:  false,
					Message: msg,
					File:    file,
				})
			}
		}
	}

	return results, nil
}

func (r *Runner) RunScript(scriptPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultLuaTimeout)
	defer cancel()

	L := newSandboxedState(ctx)
	defer L.Close()

	L.SetGlobal("workdir", lua.LString(r.workDir))
	L.SetGlobal("print", L.NewFunction(func(L *lua.LState) int {
		msg := L.CheckString(1)
		fmt.Println(msg)
		return 0
	}))

	return L.DoFile(scriptPath)
}

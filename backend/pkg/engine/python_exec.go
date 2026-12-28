package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const pythonRunner = `
import json, sys, traceback
req = json.load(sys.stdin)
ns = {"__name__": "wmp_python_node"}
try:
    exec(compile(req["script"], "<python_node>", "exec"), ns)
    fn = ns.get("main")
    if not callable(fn):
        raise RuntimeError("脚本必须定义 def main(inputs)")
    out = fn(req["inputs"])
    if not isinstance(out, dict):
        raise TypeError("main(inputs) 必须返回与入参相同结构的 dict，实际返回 %s" % type(out).__name__)
    sys.stdout.write(json.dumps({"ok": True, "output": out}, ensure_ascii=False, default=str))
except Exception as e:
    tb = traceback.format_exc(limit=3)
    sys.stdout.write(json.dumps({"ok": False, "error": "%s: %s" % (type(e).__name__, e), "traceback": tb}, ensure_ascii=False))
`

func pythonBinary() string {
	if b := os.Getenv("WMP_PYTHON_BIN"); b != "" {
		return b
	}
	for _, c := range []string{"python3", "python"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

// runPythonMain 真实执行用户脚本中的 main(inputs)，inputs 为上一模块处理结果。
func runPythonMain(script string, inputs map[string]any, timeoutMs int) (map[string]any, error) {
	bin := pythonBinary()
	if bin == "" {
		return nil, errors.New("运行环境没有 python3，无法执行 Python 方法")
	}
	if timeoutMs <= 0 {
		timeoutMs = 3000
	}
	if timeoutMs > 30000 {
		timeoutMs = 30000
	}
	req, _ := json.Marshal(map[string]any{"script": script, "inputs": inputs})
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-I", "-c", pythonRunner)
	cmd.Stdin = bytes.NewReader(req)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("Python 方法执行超时（%d ms）", timeoutMs)
	}
	if stdout.Len() > 1<<20 {
		return nil, errors.New("Python 方法输出超过 1MB 限制")
	}
	if err != nil && stdout.Len() == 0 {
		return nil, fmt.Errorf("Python 进程执行失败：%v %s", err, strings.TrimSpace(stderr.String()))
	}
	var res struct {
		OK     bool           `json:"ok"`
		Output map[string]any `json:"output"`
		Error  string         `json:"error"`
	}
	if jerr := json.Unmarshal(stdout.Bytes(), &res); jerr != nil {
		return nil, fmt.Errorf("Python 方法输出不是合法 JSON：%s", strings.TrimSpace(stdout.String()+stderr.String()))
	}
	if !res.OK {
		return nil, errors.New(res.Error)
	}
	if res.Output == nil {
		return nil, errors.New("main(inputs) 返回为空")
	}
	return res.Output, nil
}

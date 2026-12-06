package outline

import (
	"fmt"
	"strings"
	"testing"
)

var (
	benchSymsSink []Symbol
	benchBoolSink bool
)

// makeGoSample 生成约 400 行的 Go 示例源码，包含常量组、类型、方法、泛型、普通函数、注释和嵌套块。
func makeGoSample() string {
	var b strings.Builder
	b.WriteString("package sample\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\n")
	b.WriteString("const (\n\tKindAlpha = iota\n\tKindBeta\n\tKindGamma\n\tKindDelta\n)\n\n")
	b.WriteString("var globalName = \"grove\"\n\n")
	for i := range 8 {
		fmt.Fprintf(&b, "// Service%d 负责一组业务处理。\ntype Service%d struct {\n\tid int\n\tname string\n\titems []string\n}\n\n", i, i)
		fmt.Fprintf(&b, "func (s *Service%d) Run(ctx string, n int) error {\n", i)
		b.WriteString("\t// 前置检查与字符串处理\n")
		b.WriteString("\tvar sb strings.Builder\n")
		b.WriteString("\tfor k := range n {\n")
		b.WriteString("\t\tif k%2 == 0 {\n")
		b.WriteString("\t\t\tsb.WriteString(\"even { item }\")\n")
		b.WriteString("\t\t} else {\n")
		b.WriteString("\t\t\tsb.WriteString(\"odd \\\"quoted\\\"\")\n")
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")
		b.WriteString("\tif sb.Len() == 0 {\n")
		b.WriteString("\t\treturn fmt.Errorf(\"empty: %s\", ctx)\n")
		b.WriteString("\t}\n")
		b.WriteString("\ts.name = sb.String()\n")
		b.WriteString("\treturn nil\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "func (s Service%d) Summary() string {\n\treturn fmt.Sprintf(\"%%d:%%s\", s.id, s.name)\n}\n\n", i)
		fmt.Fprintf(&b, "func helper%d(a, b int) int {\n\tif a > b {\n\t\treturn a - b\n\t}\n\treturn b - a\n}\n\n", i)
	}
	return b.String()
}

// makeJSSample 生成约 400 行的 TypeScript / JS 示例源码。
func makeJSSample() string {
	var b strings.Builder
	b.WriteString("import { readFile } from 'fs/promises';\nimport path from 'path';\n\n")
	for i := range 12 {
		fmt.Fprintf(&b, "// 模块 %d 的服务类\nexport class Handler%d {\n", i, i)
		b.WriteString("  constructor(opts) {\n")
		b.WriteString("    this.opts = opts || {};\n")
		b.WriteString("    this.cache = new Map();\n")
		b.WriteString("  }\n")
		b.WriteString("  async handle(req) {\n")
		b.WriteString("    /* 多行注释\n")
		b.WriteString("       说明参数校验逻辑 */\n")
		b.WriteString("    const key = `${req.method}:${req.url}`;\n")
		b.WriteString("    if (this.cache.has(key)) {\n")
		b.WriteString("      return this.cache.get(key);\n")
		b.WriteString("    }\n")
		b.WriteString("    const data = await readFile(path.join('.', 'a.txt'), 'utf8');\n")
		b.WriteString("    this.cache.set(key, data);\n")
		b.WriteString("    return data;\n")
		b.WriteString("  }\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "export async function fetchItem%d(id) {\n", i)
		b.WriteString("  const url = `/api/items/${id}`;\n")
		b.WriteString("  for (let retry = 0; retry < 3; retry++) {\n")
		b.WriteString("    if (retry > 1) {\n")
		b.WriteString("      console.log('retrying', url);\n")
		b.WriteString("    }\n")
		b.WriteString("  }\n")
		b.WriteString("  return { id, url };\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "export const transform%d = (input, flag) => {\n", i)
		b.WriteString("  const out = [];\n")
		b.WriteString("  for (const x of input) {\n")
		b.WriteString("    out.push(flag ? x * 2 : x + 1);\n")
		b.WriteString("  }\n")
		b.WriteString("  return out;\n")
		b.WriteString("};\n\n")
	}
	return b.String()
}

// makePythonSample 生成约 400 行的 Python 示例源码（含空格与 Tab 缩进、三引号文档字符串、注释、嵌套函数）。
func makePythonSample() string {
	var b strings.Builder
	b.WriteString("import os\nimport sys\nfrom typing import List, Optional\n\n")
	for i := range 10 {
		fmt.Fprintf(&b, "class Worker%d:\n", i)
		b.WriteString("    \"\"\"\n")
		b.WriteString("    文档字符串里的伪代码：\n")
		b.WriteString("    def not_a_func():\n")
		b.WriteString("        pass\n")
		b.WriteString("    \"\"\"\n\n")
		b.WriteString("    def __init__(self, name: str, limit: int = 10):\n")
		b.WriteString("        self.name = name  # 行尾注释\n")
		b.WriteString("        self.limit = limit\n")
		b.WriteString("        self.items: List[str] = []\n\n")
		b.WriteString("    async def process(self, payload: List[str]) -> int:\n")
		b.WriteString("        # 处理每一项\n")
		b.WriteString("        total = 0\n")
		b.WriteString("        def normalize(s: str) -> str:\n")
		b.WriteString("            return s.strip().lower()\n")
		b.WriteString("        for row in payload:\n")
		b.WriteString("            if not row or row.startswith('#'):\n")
		b.WriteString("                continue\n")
		b.WriteString("            val = normalize(row)\n")
		b.WriteString("            if len(val) > 0:\n")
		b.WriteString("                self.items.append(val)\n")
		b.WriteString("                total += len(val)\n")
		b.WriteString("        return total\n\n")
		fmt.Fprintf(&b, "def run_task_%d(items: List[str]) -> Optional[int]:\n", i)
		b.WriteString("\tif not items:\n")
		b.WriteString("\t\treturn None\n")
		b.WriteString("\tacc = 0\n")
		b.WriteString("\tfor x in items:\n")
		b.WriteString("\t\tacc += len(x)\n")
		b.WriteString("\treturn acc\n\n")
	}
	return b.String()
}

// makeRustSample 生成约 400 行的 Rust 示例源码。
func makeRustSample() string {
	var b strings.Builder
	b.WriteString("use std::collections::HashMap;\nuse std::io::{self, Read};\n\n")
	for i := range 12 {
		fmt.Fprintf(&b, "pub struct Engine%d {\n", i)
		b.WriteString("    id: usize,\n")
		b.WriteString("    labels: HashMap<String, String>,\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "pub enum State%d {\n", i)
		b.WriteString("    Idle,\n")
		b.WriteString("    Running(usize),\n")
		b.WriteString("    Failed(String),\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "impl Engine%d {\n", i)
		b.WriteString("    // 执行单步状态迁移\n")
		b.WriteString("    pub async fn step(&mut self, input: &str) -> io::Result<usize> {\n")
		b.WriteString("        let mut total = 0usize;\n")
		b.WriteString("        for line in input.lines() {\n")
		b.WriteString("            if line.trim().is_empty() {\n")
		b.WriteString("                continue;\n")
		b.WriteString("            }\n")
		b.WriteString("            if let Some((k, v)) = line.split_once('=') {\n")
		b.WriteString("                self.labels.insert(k.to_string(), v.to_string());\n")
		b.WriteString("                total += v.len();\n")
		b.WriteString("            }\n")
		b.WriteString("        }\n")
		b.WriteString("        Ok(total + self.id)\n")
		b.WriteString("    }\n\n")
		b.WriteString("    const unsafe fn flags() -> u32 {\n")
		b.WriteString("        let mask = 0x0f;\n")
		b.WriteString("        mask | 0x10\n")
		b.WriteString("    }\n")
		b.WriteString("}\n\n")
	}
	return b.String()
}

// makeCppSample 生成约 450 行的 C++ 示例源码，函数体占主体且含注释、字符串、字符、数字分隔符与嵌套花括号。
func makeCppSample() string {
	var b strings.Builder
	b.WriteString("#include <string>\n#include <vector>\n#include <cstdint>\n\n")
	b.WriteString("#if 0\nint disabled_fn(int x) {\n    return x;\n}\n#else\n")
	b.WriteString("namespace grove {\n\n")
	for i := range 9 {
		fmt.Fprintf(&b, "template <typename T>\nclass Buffer%d {\npublic:\n", i)
		fmt.Fprintf(&b, "    Buffer%d();\n", i)
		fmt.Fprintf(&b, "    explicit Buffer%d(size_t cap) : cap_(cap) {}\n", i)
		fmt.Fprintf(&b, "    ~Buffer%d();\n", i)
		b.WriteString("    const std::vector<T>& items() const;\n")
		b.WriteString("    bool operator==(const Buffer0& other) const;\n")
		b.WriteString("private:\n    size_t cap_;\n};\n\n")
		fmt.Fprintf(&b, "const std::string& Buffer%d::format(const char* prefix, int count) const {\n", i)
		b.WriteString("    // 单行注释里的 { 花括号 }\n")
		b.WriteString("    /* 块注释开始\n")
		b.WriteString("       void fake_in_comment() { return; }\n")
		b.WriteString("       块注释结束 */\n")
		b.WriteString("    static std::string out;\n")
		b.WriteString("    out.clear();\n")
		b.WriteString("    const int big = 1'000'000;\n")
		b.WriteString("    char open = '{';\n")
		b.WriteString("    char close = '}';\n")
		b.WriteString("    for (int k = 0; k < count && k < big; ++k) {\n")
		b.WriteString("        if (k % 2 == 0) {\n")
		b.WriteString("            out += \"{ escaped \\\"quote\\\" }\";\n")
		b.WriteString("        } else {\n")
		b.WriteString("            out.push_back(open);\n")
		b.WriteString("            out += prefix;\n")
		b.WriteString("            out.push_back(close);\n")
		b.WriteString("        }\n")
		b.WriteString("    }\n")
		b.WriteString("    auto fn = [&](int v) {\n")
		b.WriteString("        return v * 2 + count;\n")
		b.WriteString("    };\n")
		b.WriteString("    if (fn(count) > 10) {\n")
		b.WriteString("        out += \"done\"; // 尾注释 {\n")
		b.WriteString("    }\n")
		b.WriteString("    return out;\n")
		b.WriteString("}\n\n")
	}
	b.WriteString("} // namespace grove\n#endif\n\n")
	b.WriteString("extern \"C\" {\nint c_entry(int argc, const char** argv) {\n    return argc > 0 && argv != nullptr ? 0 : 1;\n}\n}\n")
	return b.String()
}

// makeMarkdownSample 生成约 350 行的 Markdown 示例文档。
func makeMarkdownSample() string {
	var b strings.Builder
	b.WriteString("# Architecture Overview\n\nIntroductory paragraph explaining the multi-repo workbench.\n\n")
	for i := range 12 {
		fmt.Fprintf(&b, "## Section %d: Subsystem *Core*\n\n", i)
		b.WriteString("Some descriptive text with `inline code` and details about scheduling, rendering, and state.\n")
		b.WriteString("Another paragraph line explaining how components communicate across boundaries.\n\n")
		fmt.Fprintf(&b, "### Details %d.1\n\n", i)
		b.WriteString("- First bullet point describing invariants\n")
		b.WriteString("- Second bullet point describing memory budgets\n")
		b.WriteString("- Third bullet point describing thread safety\n\n")
		b.WriteString("```go\n// # Not a heading inside fenced code\nfunc example() {\n    println(\"ok\")\n}\n```\n\n")
		fmt.Fprintf(&b, "#### Notes %d.1.1\n\n", i)
		b.WriteString("Closing note for this section with a short summary paragraph.\n\n")
	}
	return b.String()
}

// makeYAMLSample 生成约 350 行的 YAML 示例配置。
func makeYAMLSample() string {
	var b strings.Builder
	b.WriteString("# CI Pipeline Configuration\nname: build-and-test\n\non:\n  push:\n    branches:\n      - main\n  pull_request:\n    branches:\n      - main\n\n")
	b.WriteString("env:\n  GOTOOLCHAIN: auto\n  CGO_ENABLED: 0\n\n")
	for i := range 18 {
		fmt.Fprintf(&b, "job-%d.stage:\n", i)
		b.WriteString("  runs-on: macos-15\n")
		b.WriteString("  timeout-minutes: 20\n")
		b.WriteString("  # 步骤列表\n")
		b.WriteString("  steps:\n")
		b.WriteString("    - name: Checkout repository\n")
		b.WriteString("      uses: actions/checkout@v4\n")
		b.WriteString("    - name: Setup Go\n")
		b.WriteString("      uses: actions/setup-go@v5\n")
		b.WriteString("      with:\n")
		b.WriteString("        go-version-file: go.mod\n")
		b.WriteString("    - name: Run unit tests\n")
		b.WriteString("      run: go test -race ./...\n")
		b.WriteString("    - name: Build binary\n")
		b.WriteString("      run: go build ./...\n\n")
	}
	return b.String()
}

// makeShellSample 生成约 350 行的 Shell 脚本样本。
func makeShellSample() string {
	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\nset -euo pipefail\n\n")
	for i := range 20 {
		fmt.Fprintf(&b, "# 任务 %d\n", i)
		fmt.Fprintf(&b, "task_%d() {\n", i)
		b.WriteString("  local dir=\"$1\"\n")
		b.WriteString("  if [ -d \"$dir\" ]; then\n")
		b.WriteString("    echo \"checking $dir\"\n")
		b.WriteString("  fi\n")
		b.WriteString("  for f in \"$dir\"/*; do\n")
		b.WriteString("    test -f \"$f\" && printf '%s\\n' \"$f\"\n")
		b.WriteString("  done\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "function deploy-step-%d {\n", i)
		b.WriteString("  local target=\"${1:-staging}\"\n")
		b.WriteString("  echo \"deploying to $target\"\n")
		b.WriteString("  return 0\n")
		b.WriteString("}\n\n")
	}
	return b.String()
}

func BenchmarkOutlineParse(b *testing.B) {
	cases := []struct {
		name string
		file string
		text string
	}{
		{"Go", "service.go", makeGoSample()},
		{"JS", "handler.ts", makeJSSample()},
		{"Python", "worker.py", makePythonSample()},
		{"Rust", "engine.rs", makeRustSample()},
		{"Cpp", "buffer.cpp", makeCppSample()},
		{"Markdown", "README.md", makeMarkdownSample()},
		{"YAML", "ci.yml", makeYAMLSample()},
		{"Shell", "deploy.sh", makeShellSample()},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				benchSymsSink = Parse(tc.file, tc.text)
			}
		})
	}
}

func BenchmarkSupported(b *testing.B) {
	files := []string{
		"a.go", "a.ts", "a.py", "a.rs", "a.cpp", "a.yml", "a.sh", "a.md", "a.txt", "a.json",
	}
	b.ReportAllocs()
	for b.Loop() {
		ok := false
		for _, f := range files {
			ok = Supported(f) || ok
		}
		benchBoolSink = ok
	}
}

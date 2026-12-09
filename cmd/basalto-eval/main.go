// Command basalto-eval runs the US-5 mini-eval (see eval/README.md):
//
//	basalto-eval corpus --db <path> <transcripts>...   build a DB from Claude Code transcripts
//	basalto-eval export --db <path> --out eval/corpus.jsonl
//	basalto-eval run [--model m] [--hook-p95 7.3ms] [--out eval/report.md]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/eval"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx := context.Background()
	switch os.Args[1] {
	case "corpus":
		fs := flag.NewFlagSet("corpus", flag.ExitOnError)
		db := fs.String("db", "", "Basalto DB to build")
		fs.Parse(os.Args[2:])
		if *db == "" || fs.NArg() == 0 {
			usage()
		}
		res, err := eval.BuildCorpus(ctx, *db, fs.Args())
		check(err)
		fmt.Printf("corpus: %d events inserted, %d duplicates\n", res.Inserted, res.Duplicates)
	case "export":
		fs := flag.NewFlagSet("export", flag.ExitOnError)
		db := fs.String("db", "", "Basalto DB")
		out := fs.String("out", "eval/private/corpus.jsonl", "corpus file (real-session corpora live in eval/private, not in the public repo)")
		fs.Parse(os.Args[2:])
		f, err := os.Create(*out)
		check(err)
		n, err := eval.ExportCorpus(ctx, *db, f)
		check(err)
		check(f.Close())
		fmt.Printf("exported %d events to %s\n", n, *out)
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		model := fs.String("model", "claude-sonnet-5-5", "model for claude -p (single-provider run)")
		providers := fs.String("providers", "", "comma-separated provider:model list, e.g. claude:claude-haiku-5-5,codex:<model>,ollama:qwen3:8b (US-10)")
		numCtx := fs.Int("num-ctx", 8192, "context window for ollama models")
		memOnly := fs.Bool("memory-only", false, "run only the memory condition (when pasted results are already known)")
		ollamaTools := fs.Bool("ollama-tools", false, "ollama: give the model Basalto's tools through Ollama tool calling instead of recall (US-13)")
		rewrite := fs.Bool("rewrite", false, "ollama: ask the model for search terms before recall (US-13)")
		corpus := fs.String("corpus", "eval/private/corpus.jsonl", "corpus file (real-session corpora live in eval/private, not in the public repo)")
		questions := fs.String("questions", "eval/private/questions.yaml", "question file")
		out := fs.String("out", "eval/report.md", "report file")
		results := fs.String("results", "", "also write the raw results as JSON (default: the report path with .json)")
		hookP95 := fs.Duration("hook-p95", 0, "hook p95 from scripts/bench-record.sh")
		basalto := fs.String("basalto", "basalto", "basalto binary for the MCP server")
		fs.Parse(os.Args[2:])
		qs, err := eval.LoadQuestions(*questions)
		check(err)
		recs, err := eval.LoadCorpus(*corpus)
		check(err)
		work, err := os.MkdirTemp("", "basalto-eval")
		check(err)
		defer os.RemoveAll(work)
		db := filepath.Join(work, "db", "basalto.db")
		check(eval.InstallCorpus(ctx, db, recs))
		pasted := eval.RenderContext(recs)
		list := *providers
		if list == "" {
			list = "claude:" + *model
		}
		recall, closeRecall, err := eval.RecallFunc(ctx, db)
		check(err)
		defer closeRecall()
		var toolSrv eval.ToolServer
		if *ollamaTools {
			ts, closeTools, err := eval.ToolServerFor(ctx, db)
			check(err)
			defer closeTools()
			toolSrv = ts
		}
		var rs []eval.Result
		for _, spec := range strings.Split(list, ",") {
			name, mdl, _ := strings.Cut(strings.TrimSpace(spec), ":")
			var m eval.Model
			switch name {
			case "claude", "claude-nofacts":
				m = eval.ClaudeCLI{Model: mdl, Basalto: *basalto, DBPath: db, WorkDir: work, Timeout: 5 * time.Minute, NoFacts: name == "claude-nofacts"}
			case "codex":
				m = eval.CodexCLI{Model: mdl, Basalto: *basalto, DBPath: db, WorkDir: work, Timeout: 5 * time.Minute}
			case "ollama":
				m = eval.Ollama{Model: mdl, NumCtx: *numCtx, Recall: recall, Rewrite: *rewrite, Tools: toolSrv, Timeout: 2 * time.Minute}
			default:
				check(fmt.Errorf("unknown provider %q (claude, claude-nofacts, codex, ollama)", name))
			}
			fmt.Printf("running %s…\n", spec)
			conds := []eval.Condition{eval.Memory, eval.Pasted}
			if *memOnly {
				conds = conds[:1]
			}
			for _, r := range eval.Run(ctx, m, qs, pasted, conds...) {
				if *providers != "" {
					r.Provider = spec
				}
				rs = append(rs, r)
			}
		}
		info := eval.ReportInfo{Model: list, Date: time.Now().Format("2006-01-02"),
			CorpusEvents: len(recs), PastedTokens: len(pasted) / 4, HookP95: *hookP95}
		if *results == "" {
			*results = strings.TrimSuffix(*out, filepath.Ext(*out)) + ".json"
		}
		raw, err := json.MarshalIndent(eval.Saved{Info: info, Results: rs}, "", " ")
		check(err)
		check(os.WriteFile(*results, raw, 0o644))
		check(os.WriteFile(*out, []byte(eval.Report(info, rs)), 0o644))
		fmt.Printf("report written to %s (raw results in %s)\n", *out, *results)
	case "report":
		// Re-renders a report from saved results, without calling any model.
		fs := flag.NewFlagSet("report", flag.ExitOnError)
		results := fs.String("results", "eval/report.json", "raw results from run")
		out := fs.String("out", "", "report file (default: the results path with .md)")
		rescore := fs.String("rescore", "", "question file: score the saved answers again with its current expect groups (also rewrites the results file)")
		fs.Parse(os.Args[2:])
		raw, err := os.ReadFile(*results)
		check(err)
		var sv eval.Saved
		check(json.Unmarshal(raw, &sv))
		if *rescore != "" {
			qs, err := eval.LoadQuestions(*rescore)
			check(err)
			check(eval.Rescore(sv.Results, qs))
			raw, err = json.MarshalIndent(sv, "", " ")
			check(err)
			check(os.WriteFile(*results, raw, 0o644))
		}
		if *out == "" {
			*out = strings.TrimSuffix(*results, filepath.Ext(*results)) + ".md"
		}
		check(os.WriteFile(*out, []byte(eval.Report(sv.Info, sv.Results)), 0o644))
		fmt.Printf("report written to %s\n", *out)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: basalto-eval corpus --db <path> <transcripts>... | export --db <path> [--out f] | run [--model m] [--hook-p95 d] [--out f]")
	os.Exit(64)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "basalto-eval:", err)
		os.Exit(1)
	}
}

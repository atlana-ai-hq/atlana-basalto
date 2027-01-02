// Command basalto-eval runs the US-5 mini-eval (see eval/README.md):
//
//	basalto-eval corpus --db <path> <transcripts>...   build a DB from Claude Code transcripts
//	basalto-eval export --db <path> --out eval/corpus.jsonl
//	basalto-eval synth --out eval/corpus-public.jsonl    rebuild the public corpus (no model)
//	basalto-eval unseen --n 1 --about "<a kind of project>" --dir <folder>   have a model write a history and questions (US-14)
//	basalto-eval run [--model m] [--hook-p95 7.3ms] [--out eval/report.md]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	case "synth":
		fs := flag.NewFlagSet("synth", flag.ExitOnError)
		out := fs.String("out", "eval/corpus-public.jsonl", "corpus file")
		fs.Parse(os.Args[2:])
		f, err := os.Create(*out)
		check(err)
		recs := eval.Synth()
		check(eval.WriteCorpus(f, recs))
		check(f.Close())
		fmt.Printf("wrote %d events to %s; pasted history is about %d tokens\n", len(recs), *out, len(eval.RenderContext(recs))/4)
	case "unseen":
		// Prints only question ids and rules: whoever runs it must not learn
		// the questions before the test is over.
		fs := flag.NewFlagSet("unseen", flag.ExitOnError)
		n := fs.Int("n", 1, "the history's number; question ids start with it")
		about := fs.String("about", "", "the kind of project to invent")
		dir := fs.String("dir", "eval/private/unseen", "folder for the files")
		model := fs.String("model", "claude-sonnet-5-6", "the writer")
		bin := fs.String("claude", "claude", "claude binary")
		tries := fs.Int("tries", 3, "how many times to ask in all")
		maxCost := fs.Float64("max-cost", 1, "don't ask again once the CLI's cost estimates reach this many dollars")
		brief := fs.String("brief", "eval/unseen/writer.md", "the writer's instructions")
		fs.Parse(os.Args[2:])
		if *about == "" {
			usage()
		}
		text, err := os.ReadFile(*brief)
		check(err)
		w := eval.Writer{Bin: *bin, Model: *model, Brief: string(text), Tries: *tries, MaxCost: *maxCost, Log: os.Stdout}
		check(w.Write(ctx, *n, *about, *dir))
	case "tap":
		// An MCP server between an agent and Basalto that saves the calls (US-15).
		fs := flag.NewFlagSet("tap", flag.ExitOnError)
		log := fs.String("log", "", "file to append the tool calls to")
		fs.Parse(os.Args[2:])
		if *log == "" || fs.NArg() == 0 {
			usage()
		}
		check(eval.Tap(ctx, *log, fs.Args(), os.Stdin, os.Stdout, os.Stderr))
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
		ids := fs.String("ids", "", "comma-separated question ids: ask only these")
		resume := fs.Bool("resume", false, "keep the answers already in the results file and ask only what is missing")
		maxCost := fs.Float64("max-cost", 0, "stop once the CLIs' own cost estimates reach this many dollars (0: no cap)")
		maxInput := fs.Int("max-input-tokens", 0, "stop once the providers that report no cost used this many input tokens (0: no cap)")
		basalto := fs.String("basalto", "basalto", "basalto binary for the MCP server")
		before := fs.String("before", "", "an earlier basalto binary: ask every question with its memory too (US-15)")
		fs.Parse(os.Args[2:])
		qs, err := eval.LoadQuestions(*questions)
		check(err)
		if *ids != "" {
			want := strings.Split(*ids, ",")
			all := qs
			qs = nil
			for _, q := range all {
				if slices.Contains(want, q.ID) {
					qs = append(qs, q)
				}
			}
			if len(qs) != len(want) {
				check(fmt.Errorf("--ids: found %d of %d questions", len(qs), len(want)))
			}
		}
		if *results == "" {
			*results = strings.TrimSuffix(*out, filepath.Ext(*out)) + ".json"
		}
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
		sv := eval.Saved{Info: eval.ReportInfo{Model: list, Date: time.Now().Format("2006-01-02"),
			CorpusEvents: len(recs), PastedTokens: len(pasted) / 4, HookP95: *hookP95}}
		if *resume {
			raw, err := os.ReadFile(*results)
			check(err)
			info := sv.Info
			check(json.Unmarshal(raw, &sv))
			if sv.Info.CorpusEvents != info.CorpusEvents || sv.Info.Model != info.Model {
				check(fmt.Errorf("%s is from another corpus or other models", *results))
			}
			if info.HookP95 > 0 {
				sv.Info.HookP95 = info.HookP95
			}
		}
		caps := eval.Caps{CostUSD: *maxCost, InputTokens: *maxInput}
		save := func() {
			raw, err := json.MarshalIndent(sv, "", " ")
			check(err)
			check(os.WriteFile(*results, raw, 0o644))
			check(os.WriteFile(*out, []byte(eval.Report(sv.Info, sv.Results)), 0o644))
		}
		self, err := os.Executable()
		check(err)
		stopped := ""
		for _, spec := range strings.Split(list, ",") {
			name, mdl, _ := strings.Cut(strings.TrimSpace(spec), ":")
			var m eval.Model
			switch name {
			case "claude", "claude-nofacts":
				m = eval.ClaudeCLI{Model: mdl, Basalto: *basalto, Before: *before, Tap: self, DBPath: db, WorkDir: work, Timeout: 5 * time.Minute, NoFacts: name == "claude-nofacts"}
			case "codex":
				m = eval.CodexCLI{Model: mdl, Basalto: *basalto, Before: *before, Tap: self, DBPath: db, WorkDir: work, Timeout: 5 * time.Minute}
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
			if *before != "" {
				conds = slices.Insert(conds, 1, eval.Before)
			}
			label := ""
			if *providers != "" {
				label = strings.TrimSpace(spec)
			}
			if stopped = caps.Reached(sv.Results); stopped != "" {
				break
			}
			eval.RunEach(ctx, m, qs, pasted, conds, func(q eval.Question, c eval.Condition) bool {
				return slices.ContainsFunc(sv.Results, func(r eval.Result) bool {
					return r.Provider == label && r.Question.ID == q.ID && r.Condition == c
				})
			}, func(r eval.Result) bool {
				r.Provider = label
				if r.Err != "" {
					// A call with no answer says nothing about memory: stop, and
					// let --resume ask it again.
					sv.Failed = append(sv.Failed, r)
					stopped = "a call failed: " + r.Err
				} else {
					sv.Results = append(sv.Results, r)
					stopped = caps.Reached(sv.Results)
				}
				save()
				return stopped == ""
			})
			if stopped != "" {
				break
			}
		}
		save()
		fmt.Printf("%d answers; report written to %s (raw results in %s)\n", len(sv.Results), *out, *results)
		if stopped != "" {
			check(fmt.Errorf("stopped early: %s", stopped))
		}
	case "report":
		// Re-renders a report from saved results, without calling any model.
		fs := flag.NewFlagSet("report", flag.ExitOnError)
		results := fs.String("results", "eval/report.json", "raw results from run")
		out := fs.String("out", "", "report file (default: the results path with .md)")
		merge := fs.String("merge", "", "comma-separated raw results of other runs: join them into --results first")
		rescore := fs.String("rescore", "", "question file: score the saved answers again with its current expect groups (also rewrites the results file)")
		fs.Parse(os.Args[2:])
		if *merge != "" {
			var runs []eval.Saved
			for _, p := range strings.Split(*merge, ",") {
				raw, err := os.ReadFile(p)
				check(err)
				var one eval.Saved
				check(json.Unmarshal(raw, &one))
				runs = append(runs, one)
			}
			all, err := eval.Merge(runs)
			check(err)
			raw, err := json.MarshalIndent(all, "", " ")
			check(err)
			check(os.WriteFile(*results, raw, 0o644))
		}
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
	fmt.Fprintln(os.Stderr, "usage: basalto-eval corpus --db <path> <transcripts>... | export --db <path> [--out f] | synth [--out f] | run [--model m] [--hook-p95 d] [--out f]")
	os.Exit(64)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "basalto-eval:", err)
		os.Exit(1)
	}
}

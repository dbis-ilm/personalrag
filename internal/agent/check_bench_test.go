package agent

// Check benchmark: runs check directly (without an agent) on the demo
// thesis against both rule documents and logs every verdict with reason, so
// wrongly reported rules show. Opt-in; it needs Ollama (bge-m3 and the
// answer model) and takes a few minutes:
//
//	PERSONALRAG_CHECK_BENCH=1 PERSONALRAG_BENCH_ANSWER_MODEL=ollama/gemma4:12b-mlx \
//	  go test ./internal/agent -run TestCheckBench -v -timeout 1h

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dbis-ilm/askyourdocs"
	"github.com/firebase/genkit/go/genkit"

	"github.com/dbis-ilm/personalrag/internal/indexer"
	"github.com/dbis-ilm/personalrag/internal/rag"
	"github.com/dbis-ilm/personalrag/internal/store"
)

func TestCheckBench(t *testing.T) {
	if os.Getenv("PERSONALRAG_CHECK_BENCH") == "" {
		t.Skip("set PERSONALRAG_CHECK_BENCH=1 (needs Ollama, takes minutes)")
	}
	answerSpec := envOr("PERSONALRAG_BENCH_ANSWER_MODEL", "ollama/gemma4:12b")
	ctx := context.Background()
	p, err := askyourdocs.NewProviders(askyourdocs.ProviderConfig{
		OllamaHost: envOr("OLLAMA_HOST", "http://localhost:11434"), GPUStackURL: os.Getenv("GPUSTACK_URL"), GPUStackAPIKey: os.Getenv("GPUSTACK_API_KEY"), Timeout: 10 * time.Minute,
	}, nil, "ollama/bge-m3", answerSpec)
	if err != nil {
		t.Fatal(err)
	}
	g := genkit.Init(ctx, genkit.WithPlugins(p.Plugins()...), genkit.WithPromptFS(rag.PromptFS), genkit.WithPromptDir("prompts"))
	emb, err := p.Embedder(g, "ollama/bge-m3", 1024)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "index.db"), emb, "bge-m3", 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ix := indexer.New(g, st, nil, nil)
	go ix.Run(ctx)
	abs, err := filepath.Abs(filepath.Join(demoDir, "pruefung"))
	if err != nil {
		t.Fatal(err)
	}
	coll := store.Collection{ID: "pruefung", Name: "pruefung", Color: "#000", Folders: []string{abs}}
	if err := st.CreateCollection(ctx, coll); err != nil {
		t.Fatal(err)
	}
	if err := ix.ScanCollection(ctx, coll); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Minute); ix.Progress().Active && time.Now().Before(deadline); {
		time.Sleep(200 * time.Millisecond)
	}
	ids := map[string]int64{}
	docs, _ := st.Documents(ctx, "", "")
	for _, d := range docs {
		ids[filepath.Base(d.Path)] = d.ID
	}
	model, err := p.Model(g, answerSpec)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := rag.New(g, st, model, askyourdocs.GenerateConfig(answerSpec, askyourdocs.GenerateOptions{NumCtx: 16384, KeepAlive: "30m"}))
	if err != nil {
		t.Fatal(err)
	}
	server := New(st, eng, "bench").InApp()
	thesis := ids["bachelorarbeit-jana-meier.docx"]
	for _, rules := range []string{"leitfaden-abschlussarbeiten.pdf", "pruefungsordnung-bachelor-informatik.pdf"} {
		started := time.Now()
		out, _, err := server.check(ctx, CheckIn{DocumentID: thesis, ReferenceDocumentID: ids[rules]})
		if err != nil {
			t.Fatalf("%s: %v", rules, err)
		}
		t.Logf("=== check against %s [%s] in %s: %d met, %d violated, %d cannot tell; %s", rules, answerSpec, time.Since(started).Round(time.Second), out.Met, out.Violated, out.CannotTell, out.Note)
		for _, r := range out.Results {
			t.Logf("  %-11s judged=%-5v %s | %s | page %q | %s", r.Verdict, r.Judged, r.Where, r.Rule, r.Page, r.Reason)
		}
	}
}

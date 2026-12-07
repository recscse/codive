package graph

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/indexer"
)

// writeSyntheticSpring writes n Java files: controller, service interface,
// implementation and repository per module, each about 40 lines.
func writeSyntheticSpring(tb testing.TB, root string, modules int) {
	tb.Helper()
	for i := 0; i < modules; i++ {
		pkg := fmt.Sprintf("com.acme.m%d", i)
		dir := filepath.Join(root, "src", "main", "java", "com", "acme", fmt.Sprintf("m%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
		files := map[string]string{
			"Item.java": "package " + pkg + ";\nimport jakarta.persistence.*;\n@Entity\npublic class Item {\n  @Id Long id;\n  String name;\n  public String getName() { return name; }\n}\n",
			"ItemRepository.java": "package " + pkg + ";\nimport org.springframework.data.jpa.repository.JpaRepository;\n" +
				"public interface ItemRepository extends JpaRepository<Item, Long> {\n  java.util.List<Item> findByName(String name);\n}\n",
			"ItemService.java": "package " + pkg + ";\npublic interface ItemService {\n  Item get(Long id);\n  Item create(String name);\n}\n",
			"ItemServiceImpl.java": "package " + pkg + ";\nimport org.springframework.stereotype.Service;\n@Service\npublic class ItemServiceImpl implements ItemService {\n" +
				"  private final ItemRepository repo;\n  public ItemServiceImpl(ItemRepository repo) { this.repo = repo; }\n" +
				"  public Item get(Long id) { return repo.findById(id).orElseThrow(); }\n" +
				"  public Item create(String name) { Item i = new Item(); check(name); return repo.save(i); }\n" +
				"  private void check(String n) { if (n.isEmpty()) throw new IllegalArgumentException(); }\n}\n",
			"ItemController.java": "package " + pkg + ";\nimport org.springframework.web.bind.annotation.*;\n@RestController\n@RequestMapping(\"/api/m" + strconv.Itoa(i) + "\")\n" +
				"public class ItemController {\n  private final ItemService svc;\n  public ItemController(ItemService svc) { this.svc = svc; }\n" +
				"  @GetMapping(\"/{id}\") public Item get(@PathVariable Long id) { return svc.get(id); }\n" +
				"  @PostMapping public Item create(@RequestParam String name) { return svc.create(name); }\n}\n",
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				tb.Fatal(err)
			}
		}
	}
}

// TestJavaGraphBuildTiming reports how long indexing and the graph build take
// for a synthetic Spring project. Set CODIVE_JAVA_BENCH_MODULES (5 files per
// module) to run it; it is skipped otherwise.
func TestJavaGraphBuildTiming(t *testing.T) {
	modules, _ := strconv.Atoi(os.Getenv("CODIVE_JAVA_BENCH_MODULES"))
	if modules <= 0 {
		t.Skip("set CODIVE_JAVA_BENCH_MODULES to run")
	}
	root := t.TempDir()
	writeSyntheticSpring(t, root, modules)
	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()

	start := time.Now()
	res, err := indexer.Rebuild(ctx, database, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	indexTime := time.Since(start)

	javaParseCache.Range(func(k, _ any) bool { javaParseCache.Delete(k); return true })
	start = time.Now()
	snap, err := BuildGraph(ctx, database, root)
	if err != nil {
		t.Fatal(err)
	}
	cold := time.Since(start)

	start = time.Now()
	if _, err := BuildGraph(ctx, database, root); err != nil {
		t.Fatal(err)
	}
	warm := time.Since(start)

	t.Setenv(javaASTEnv, "0")
	start = time.Now()
	if _, err := BuildGraph(ctx, database, root); err != nil {
		t.Fatal(err)
	}
	off := time.Since(start)

	t.Logf("files=%d symbols=%d index=%v graph(cold parse)=%v graph(cached parse)=%v graph(java pass off)=%v nodes=%d edges=%d files/s(cold)=%.0f",
		res.FileCount, res.SymbolCount, indexTime.Round(time.Millisecond), cold.Round(time.Millisecond), warm.Round(time.Millisecond),
		off.Round(time.Millisecond), snap.TotalNodes, snap.TotalEdges, float64(res.FileCount)/cold.Seconds())
}

package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The audit's false negative: a Java service with test classes in two Maven
// modules was reported as having no tests. Java tests are named
// <Class>Test, <Class>Tests, <Class>IT or <Class><Something>Test; others are
// found because they mention the class (@InjectMocks, imports).
func TestFindTestsForJavaAcrossModules(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx := context.Background()
	now := time.Now().UTC()

	files := map[string]string{
		"lsmvAdverseEvent/src/main/java/com/x/SafetyMultiLangServiceImpl.java":        "public class SafetyMultiLangServiceImpl implements SafetyMultiLangService {}",
		"lsmvAdverseEvent/src/test/java/com/x/SafetyMultiLangServiceImplTest.java":    "class SafetyMultiLangServiceImplTest { @Test void saves() {} }",
		"lsmv-web/web/src/test/java/com/x/SafetyMultiLangServiceImplTest.java":        "class SafetyMultiLangServiceImplTest {}",
		"lsmv-web/web/src/test/java/com/x/SafetyMultiLangServiceImplPrivacyTest.java": "class SafetyMultiLangServiceImplPrivacyTest {}",
		"lsmvAdverseEvent/src/test/java/com/x/CaseFlowIT.java":                        "class CaseFlowIT { @InjectMocks SafetyMultiLangServiceImpl service; }",
		"lsmvAdverseEvent/src/main/java/com/x/SafetyServiceImpl.java":                 "class SafetyServiceImpl { SafetyMultiLangServiceImpl s; }",
		"lsmvAdverseEvent/src/test/java/com/x/OtherServiceTest.java":                  "class OtherServiceTest {}",
	}
	var recs []FileRecord
	for p := range files {
		recs = append(recs, FileRecord{Path: p, Language: "Java", SizeBytes: 1, ContentHash: p, LastModified: now, LastIndexed: now})
	}
	if err := SaveFiles(ctx, database, recs); err != nil {
		t.Fatal(err)
	}
	if err := SaveFTS(ctx, database, files); err != nil {
		t.Fatal(err)
	}
	if err := SaveSymbols(ctx, database, []SymbolRecord{
		{FilePath: "lsmvAdverseEvent/src/test/java/com/x/SafetyMultiLangServiceImplTest.java", Name: "saves", Kind: "method", Signature: "@Test void saves()", LineNumber: 1},
		{FilePath: "lsmvAdverseEvent/src/test/java/com/x/SafetyMultiLangServiceImplTest.java", Name: "verify", Kind: "method", Signature: "verify(repo)", LineNumber: 2},
	}); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{
		"SafetyMultiLangServiceImpl",
		"SafetyMultiLangServiceImpl.populateMultiLangDataPrivacyField",
		"lsmvAdverseEvent/src/main/java/com/x/SafetyMultiLangServiceImpl.java",
	} {
		tests, search, err := FindTestsForDetailed(ctx, database, target)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, tl := range tests {
			got[tl.TestFilePath] = tl.Reason
		}
		for _, want := range []string{
			"lsmvAdverseEvent/src/test/java/com/x/SafetyMultiLangServiceImplTest.java",
			"lsmv-web/web/src/test/java/com/x/SafetyMultiLangServiceImplTest.java",
			"lsmv-web/web/src/test/java/com/x/SafetyMultiLangServiceImplPrivacyTest.java",
		} {
			if !strings.HasPrefix(got[want], "named after") {
				t.Errorf("%s: %s not found by name (got %v)", target, want, got)
			}
		}
		if got["lsmvAdverseEvent/src/test/java/com/x/CaseFlowIT.java"] != "mentions SafetyMultiLangServiceImpl" {
			t.Errorf("%s: the @InjectMocks test was not found (got %v)", target, got)
		}
		for _, notTest := range []string{
			"lsmvAdverseEvent/src/main/java/com/x/SafetyServiceImpl.java",
			"lsmvAdverseEvent/src/test/java/com/x/OtherServiceTest.java",
		} {
			if _, ok := got[notTest]; ok {
				t.Errorf("%s: %s is not a test of the class", target, notTest)
			}
		}
		if search.Subject != "SafetyMultiLangServiceImpl" || search.FilesIndexed != len(files) {
			t.Errorf("%s: search = %+v", target, search)
		}
		for _, tl := range tests {
			if strings.HasSuffix(tl.TestFilePath, "lsmvAdverseEvent/src/test/java/com/x/SafetyMultiLangServiceImplTest.java") {
				if len(tl.TestNames) != 1 || tl.TestNames[0] != "saves (L1)" {
					t.Errorf("test names = %v, want only the @Test method", tl.TestNames)
				}
			}
		}
	}
}

func TestIsTestPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a/src/test/java/FooTest.java":   true,
		"FooTests.java":                  true,
		"FooIT.java":                     true,
		"TestFoo.java":                   true,
		"pkg/auth_test.go":               true,
		"web/auth.spec.ts":               true,
		"test_auth.py":                   true,
		"a/src/main/java/Foo.java":       false,
		"a/src/main/java/Testimony.java": false,
		"a/src/main/java/Latest.java":    false,
	} {
		if got := IsTestPath(p); got != want {
			t.Errorf("IsTestPath(%s) = %v, want %v", p, got, want)
		}
	}
}

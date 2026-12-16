package symbols

import (
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
)

// A Spring service whose method bodies hold the statements the line patterns
// used to take for declarations: calls at the start of a line, calls split
// over lines, stream chains with lambdas, getter chains, a lambda block and
// an anonymous class.
const javaCallsNotDecls = `package com.x;

import java.util.List;

@Service("safetyMultiLangService")
@Transactional
public class SafetyMultiLangServiceImpl implements SafetyMultiLangService {

    @Autowired
    private SafetyRepo repo;

    @Override
    public void save(SafetyDTO dto) {
        if (dto != null)
            saveMultiLangReductedField(dto, repo, "x");
        saveMultiLangReductedField(dto,
            repo, "x");
        List<String> names = dto.getItems().stream()
            .filter(i -> i != null)
            .map(i -> i.getName())
            .collect(Collectors.toList());
        String s = dto.getSafetyReport()
            .getCaseId();
        dto.getSafetyReport().setCaseId(s);
        Runnable r = () -> {
            doWork(dto);
        };
        new Thread(r) {
            @Override
            public void run() { doWork(dto); }
        };
    }

    /**
     * Javadoc.
     */
    @Override
    public void populateMultiLangDataPrivacyField(SafetyDTO dto, String lang) {
        privacy.populate(dto, lang);
    }
}
`

func TestJavaCallsAreNotDeclarations(t *testing.T) {
	syms, err := ExtractSymbols("SafetyMultiLangServiceImpl.java", "Java", []byte(javaCallsNotDecls))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range syms {
		if s.Kind != "annotation" {
			got[s.Kind+" "+s.Name] = s.LineNumber
		}
	}
	want := map[string]int{
		"class SafetyMultiLangServiceImpl":         7,
		"method save":                              13,
		"method populateMultiLangDataPrivacyField": 38,
	}
	for k, line := range want {
		if got[k] != line {
			t.Errorf("%s: line %d, want %d", k, got[k], line)
		}
	}
	if len(got) != len(want) {
		t.Errorf("declarations = %v, want only %v", got, want)
	}
	for _, s := range syms {
		if s.Name == "populateMultiLangDataPrivacyField" && !strings.Contains(s.Signature, "@Override") {
			t.Errorf("signature lost its annotation: %q", s.Signature)
		}
	}
}

// A C# or Java call statement must not read as a declaration whose return
// type is the line's indentation.
func TestOOPMethodRegexNeedsAReturnType(t *testing.T) {
	for _, line := range []string{
		`            saveMultiLangReductedField(dto, repo, "x");`,
		`        doWork(dto);`,
	} {
		if name, ok := oopMethodName(line); ok {
			t.Errorf("%q read as a declaration of %s", line, name)
		}
	}
	for line, want := range map[string]string{
		`    public void save(SafetyDTO dto) {`:   "save",
		`    void helper() {`:                     "helper",
		`    List<Map<String, X>> load(int id) {`: "load",
		`    private static String[] names() {`:   "names",
	} {
		if name, ok := oopMethodName(line); !ok || name != want {
			t.Errorf("%q: got %q, %v; want %q", line, name, ok, want)
		}
	}
}

func TestSkeletonJavaHeaderAndRanges(t *testing.T) {
	out := GenerateSkeleton("SafetyMultiLangServiceImpl.java", "Java", []byte(javaCallsNotDecls), nil)
	if strings.Contains(out, "{ {") {
		t.Errorf("class line opens twice:\n%s", out)
	}
	if n := strings.Count(out, `@Service("safetyMultiLangService")`); n != 1 {
		t.Errorf("@Service shown %d times, want once:\n%s", n, out)
	}
	for _, want := range []string{
		"L13–L32 (doc from L12)",
		"L38–L40 (doc from L34)",
		"(3 declarations indexed)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("skeleton lacks %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"saveMultiLangReductedField", "doWork", "getCaseId", "filter"} {
		if strings.Contains(out, bad) {
			t.Errorf("skeleton lists the call %s:\n%s", bad, out)
		}
	}
}

func TestSectionLabelWholeWords(t *testing.T) {
	for name, want := range map[string]string{
		"setCaseId": "Setter: setCaseId",
		"settle":    "settle",
		"getaway":   "getaway",
		"get_name":  "Getter: get_name",
	} {
		if got := sectionLabel(db.SymbolRecord{Name: name, Kind: "method"}); got != want {
			t.Errorf("sectionLabel(%s) = %q, want %q", name, got, want)
		}
	}
}

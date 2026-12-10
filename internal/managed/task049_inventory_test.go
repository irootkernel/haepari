package managed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// managedSourceFuncs parses the non-test Go files of this package and returns
// every function declaration keyed by its receiver-qualified name.
func managedSourceFuncs() map[string]*ast.FuncDecl {
	files, err := filepath.Glob("*.go")
	gomega.Expect(err).NotTo(gomega.HaveOccurred())
	funcs := map[string]*ast.FuncDecl{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		gomega.Expect(err).NotTo(gomega.HaveOccurred(), name)
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			key := fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				switch recv := fn.Recv.List[0].Type.(type) {
				case *ast.StarExpr:
					key = "(*" + recv.X.(*ast.Ident).Name + ")." + key
				case *ast.Ident:
					key = "(" + recv.Name + ")." + key
				}
			}
			gomega.Expect(funcs).NotTo(gomega.HaveKey(key), key)
			funcs[key] = fn
		}
	}
	return funcs
}

func selectorCalls(fn *ast.FuncDecl, method string) []*ast.CallExpr {
	var calls []*ast.CallExpr
	if fn.Body == nil {
		return nil
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == method {
				calls = append(calls, call)
			}
		}
		return true
	})
	return calls
}

var _ = ginkgo.Describe("Task049CommitInventory", ginkgo.Label("unit"), func() {
	// A new commit path, commitTxCallers commit or VM-observation reader must
	// reopen the change-marker audit and D-CO-12 instead of passing silently.
	ginkgo.It("pins every bypass commit and the single commitTxCallers call site", func() {
		funcs := managedSourceFuncs()
		var committing, commitTxCallers []string
		for name, fn := range funcs {
			for _, call := range selectorCalls(fn, "Commit") {
				if len(call.Args) == 0 {
					committing = append(committing, name)
					break
				}
			}
			for _, call := range selectorCalls(fn, "commitTx") {
				literal, ok := call.Args[1].(*ast.Ident)
				if ok && literal.Name == "true" {
					commitTxCallers = append(commitTxCallers, name+":true")
				} else {
					commitTxCallers = append(commitTxCallers, name)
				}
			}
		}
		sort.Strings(committing)
		sort.Strings(commitTxCallers)
		gomega.Expect(committing).To(gomega.Equal([]string{"(*Ledger).CommitEffectiveConfig", "(*Ledger).VMResources", "(*Ledger).commitLocks", "(*Ledger).commitTx", "NewLedger"}))
		gomega.Expect(commitTxCallers).To(gomega.Equal([]string{"(*Ledger).ObserveVM", "(*Ledger).commit:true"}))
	})

	ginkgo.It("runs no autocommit write on the database handle", func() {
		for name, fn := range managedSourceFuncs() {
			for _, method := range []string{"Exec", "ExecContext"} {
				for _, call := range selectorCalls(fn, method) {
					switch recv := call.Fun.(*ast.SelectorExpr).X.(type) {
					case *ast.Ident:
						gomega.Expect(recv.Name).NotTo(gomega.Equal("db"), name)
					case *ast.SelectorExpr:
						gomega.Expect(recv.Sel.Name).NotTo(gomega.Equal("db"), name)
					}
				}
			}
		}
	})

	ginkgo.It("keeps managed_vm_observations within the six known files", func() {
		var found []string
		for _, top := range []string{"../../internal", "../../cmd"} {
			gomega.Expect(filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return err
				}
				data, err := os.ReadFile(path)
				if err == nil && strings.Contains(string(data), "managed_vm_observations") {
					found = append(found, filepath.ToSlash(path))
				}
				return err
			})).To(gomega.Succeed())
		}
		sort.Strings(found)
		gomega.Expect(found).To(gomega.Equal([]string{
			"../../internal/managed/operator_diagnostic.go", "../../internal/managed/power.go", "../../internal/managed/power_recovery.go",
			"../../internal/managed/relocation.go", "../../internal/managed/scheduling.go", "../../internal/managed/vm_resources.go",
		}))
	})
})

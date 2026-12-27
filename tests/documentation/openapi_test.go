package documentation_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestOpenAPIMatchesRegisteredRoutes(t *testing.T) {
	root := filepath.Join("..", "..")
	documented := readOpenAPIRoutes(t, filepath.Join(root, "docs", "openapi.yaml"))
	registered := readRegisteredRoutes(t, filepath.Join(root, "internal", "router"))
	for route := range registered {
		if !documented[route] {
			t.Errorf("Go route missing from OpenAPI: %s", route)
		}
	}
	for route := range documented {
		// GET patterns in net/http also handle HEAD unless explicitly overridden.
		if strings.HasPrefix(route, "HEAD ") && registered["GET "+strings.TrimPrefix(route, "HEAD ")] {
			continue
		}
		if !registered[route] {
			t.Errorf("OpenAPI route not registered by Go router: %s", route)
		}
	}
}

func readOpenAPIRoutes(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	routes := make(map[string]bool)
	inPaths := false
	var currentPath string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "paths:" {
			inPaths = true
			continue
		}
		if !inPaths || line == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			break
		}
		if strings.HasPrefix(line, "  /") && strings.HasSuffix(line, ":") {
			currentPath = strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}
		if currentPath == "" || !strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "     ") {
			continue
		}
		method := strings.TrimSuffix(strings.TrimSpace(line), ":")
		switch method {
		case "get", "head", "post", "put", "patch", "delete", "options", "trace":
			route := strings.ToUpper(method) + " " + currentPath
			if routes[route] {
				t.Errorf("duplicate OpenAPI route: %s", route)
			}
			routes[route] = true
		}
	}
	if len(routes) == 0 {
		t.Fatal("no OpenAPI routes found")
	}
	return routes
}

func readRegisteredRoutes(t *testing.T, directory string) map[string]bool {
	t.Helper()
	packages, err := parser.ParseDir(token.NewFileSet(), directory, func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	routerPackage := packages["router"]
	if routerPackage == nil {
		t.Fatal("router package not found")
	}
	routes := make(map[string]bool)
	for _, file := range routerPackage.Files {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (selector.Sel.Name != "HandleFunc" && selector.Sel.Name != "Handle") {
				return true
			}
			literal, ok := call.Args[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				t.Errorf("cannot read route pattern %T for OpenAPI comparison", call.Args[0])
				return true
			}
			route, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			if routes[route] {
				t.Errorf("duplicate registered route: %s", route)
			}
			routes[route] = true
			return true
		})
	}
	if len(routes) == 0 {
		t.Fatal("no Go routes found")
	}
	return routes
}

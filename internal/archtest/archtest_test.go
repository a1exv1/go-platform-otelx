// Package archtest проверяет граф зависимостей otelx: из ядра платформы
// импортируется только buildinfo, других модулей технологий в графе нет,
// gRPC приходит только через otlptracehttp (ADR 0001, 0003, 0004).
package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	module     = "github.com/a1exv1/go-platform-otelx"
	coreModule = "github.com/a1exv1/go-platform-core"
	// platformPrefix — общий префикс модулей платформы.
	platformPrefix = "github.com/a1exv1/go-platform-"
)

// allowedCore — пакеты ядра, которые otelx может (транзитивно) импортировать.
var allowedCore = []string{"buildinfo"}

// grpcImporterPrefixes — кто вправе импортировать gRPC внутри графа otelx.
var grpcImporterPrefixes = []string{
	"google.golang.org/grpc",
	"github.com/grpc-ecosystem/",
	"google.golang.org/genproto/",
	"go.opentelemetry.io/proto/otlp/",
	// Только HTTP-экспортёр: префикс otlptrace/ пропустил бы и otlptracegrpc.
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp/", // internal/otlpconfig
}

type pkg struct {
	ImportPath string
	Imports    []string
	Deps       []string
}

// goList выполняет go list один раз на все тесты пакета.
var goList = sync.OnceValues(func() (map[string]pkg, error) {
	cmd := exec.Command("go", "list", "-deps", "-json=ImportPath,Imports,Deps", module+"/...")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w\n%s", err, stderr.String())
	}
	pkgs := map[string]pkg{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p pkg
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode go list: %w", err)
		}
		pkgs[p.ImportPath] = p
	}
	return pkgs, nil
})

// otelxPackage возвращает пакет otelx и весь список пакетов. Если пакета
// нет, тест падает: иначе переименование молча отключило бы проверки.
func otelxPackage(t *testing.T) (pkg, map[string]pkg) {
	t.Helper()
	pkgs, err := goList()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := pkgs[module]
	if !ok {
		t.Fatalf("пакет %s не найден: проверки графа не выполнены", module)
	}
	return p, pkgs
}

func TestCoreOnlyBuildinfo(t *testing.T) {
	t.Parallel()
	p, _ := otelxPackage(t)
	found := false
	for _, dep := range p.Deps {
		rel, ok := strings.CutPrefix(dep, coreModule+"/")
		if !ok || strings.HasPrefix(rel, "internal/") {
			continue
		}
		if !slices.Contains(allowedCore, rel) {
			t.Errorf("otelx импортирует %s: из core разрешён только buildinfo", dep)
		}
		found = true
	}
	if !found {
		t.Errorf("otelx не импортирует %s/buildinfo: проверка направления ничего не проверяет", coreModule)
	}
}

func TestNoOtherPlatformModules(t *testing.T) {
	t.Parallel()
	p, _ := otelxPackage(t)
	for _, dep := range p.Deps {
		if !strings.HasPrefix(dep, platformPrefix) {
			continue
		}
		if dep == coreModule || strings.HasPrefix(dep, coreModule+"/") ||
			dep == module || strings.HasPrefix(dep, module+"/") {
			continue
		}
		t.Errorf("otelx зависит от %s: модули технологий не зависят друг от друга", dep)
	}
}

func TestGRPCOnlyViaOTLPTrace(t *testing.T) {
	t.Parallel()
	p, pkgs := otelxPackage(t)
	for _, dep := range p.Deps {
		importsGRPC := slices.ContainsFunc(pkgs[dep].Imports, func(imp string) bool {
			return strings.HasPrefix(imp, "google.golang.org/grpc")
		})
		if !importsGRPC {
			continue
		}
		allowed := slices.ContainsFunc(grpcImporterPrefixes, func(prefix string) bool {
			return strings.HasPrefix(dep, prefix)
		})
		if !allowed {
			t.Errorf("%s импортирует gRPC: разрешено только через otlptracehttp (ADR 0001)", dep)
		}
	}
}

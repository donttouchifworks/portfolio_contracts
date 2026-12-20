// Command release builds the packages of one contract cluster and lays them out
// as a static registry: GOPROXY trees, go-import pages and OpenAPI specs.
//
//	go run ./tools/release -cluster content_admin -version v0.1.1 -out ../portfolio_contracts_pages
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/zip"
)

const (
	// Host of the registry and prefix of every contract module path.
	registryHost = "contracts.lavrentiev.cloud"
	// Proto files of a cluster live in <protoRoot>/<cluster>/v1.
	protoRoot = "proto/portfolio"
	// Minimum Go version required from consumers of the generated modules.
	goVersion = "1.24"
)

func main() {
	cluster := flag.String("cluster", "", "contract cluster, e.g. content_admin")
	version := flag.String("version", "", "semantic version, e.g. v0.1.1 or v0.1.1-my-branch.1")
	out := flag.String("out", "dist", "registry site root: a scratch folder or the gh-pages worktree")
	flag.Parse()

	if err := run(*cluster, *version, *out); err != nil {
		log.Fatal(err)
	}
}

func run(cluster, version, site string) error {
	if cluster == "" {
		return errors.New("-cluster is required")
	}
	if !semver.IsValid(version) || semver.Canonical(version) != version {
		return fmt.Errorf("-version %q is not a canonical semantic version like v0.1.1", version)
	}

	goPath := registryHost + "/go/" + cluster
	gwPath := registryHost + "/gateway/" + cluster
	// Published versions are immutable: sum.golang.org has already recorded their checksums.
	for _, p := range []string{goPath, gwPath} {
		if published(site, p, version) {
			return fmt.Errorf("%s@%s is already published; release a new version", p, version)
		}
	}
	if err := os.RemoveAll("gen"); err != nil {
		return fmt.Errorf("clean gen: %w", err)
	}

	if err := command(".", "go", "tool", "-modfile=tools/buf.mod", "buf", "generate", "--path", protoRoot+"/"+cluster); err != nil {
		return fmt.Errorf("generate: %w", err)
	}

	// Go types and gRPC stubs.
	goDir := filepath.Join("gen", "go", cluster)
	if err := makeModule(goDir, goPath, nil, nil); err != nil {
		return fmt.Errorf("module %s: %w", goPath, err)
	}

	// OpenAPI spec with a proper title and version.
	spec := filepath.Join("gen", "openapi", filepath.Base(protoRoot), cluster, "v1", cluster+"_service.openapi.json")
	if err := setSpecInfo(spec, cluster+" API", version); err != nil {
		return fmt.Errorf("openapi: %w", err)
	}

	// Gateway handlers with the spec embedded. The Go module of this version is not published
	// yet, so the build takes it from the local folder; the replace is dropped before packing.
	gwDir := filepath.Join("gen", "gateway", cluster)
	if err := embedSpec(gwDir, spec, version); err != nil {
		return fmt.Errorf("embed spec: %w", err)
	}
	goAbs, err := filepath.Abs(goDir)
	if err != nil {
		return err
	}
	if err := makeModule(gwDir, gwPath, map[string]string{goPath: version}, map[string]string{goPath: goAbs}); err != nil {
		return fmt.Errorf("module %s: %w", gwPath, err)
	}

	for _, m := range []struct{ dir, path string }{{goDir, goPath}, {gwDir, gwPath}} {
		if err := publishModule(site, m.dir, m.path, version); err != nil {
			return fmt.Errorf("publish %s@%s: %w", m.path, version, err)
		}
	}
	if err := publishSpec(site, cluster, version, spec); err != nil {
		return fmt.Errorf("publish spec: %w", err)
	}

	if err := publishSpec(site, cluster, version, spec); err != nil {
		return fmt.Errorf("publish spec: %w", err)
	}

	if err := publishSchema(site, cluster, version); err != nil {
		return fmt.Errorf("publish schema: %w", err)
	}

	log.Printf("built %s, %s, the OpenAPI spec and the schema at %s into %s", goPath, gwPath, version, site)

	log.Printf("built %s, %s and the OpenAPI spec at %s into %s", goPath, gwPath, version, site)
	return nil
}

// makeModule turns a directory of generated code into a Go module with the given path.
// require pins dependencies; replace points some of them to local folders for this build only.
func makeModule(dir, modPath string, require, replace map[string]string) error {
	for _, f := range []string{"go.mod", "go.sum"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	steps := [][]string{
		{"mod", "init", modPath},
		{"mod", "edit", "-go=" + goVersion},
	}
	for p, v := range require {
		steps = append(steps, []string{"mod", "edit", "-require=" + p + "@" + v})
	}
	for p, d := range replace {
		steps = append(steps, []string{"mod", "edit", "-replace=" + p + "=" + d})
	}
	steps = append(steps, []string{"mod", "tidy"}, []string{"build", "./..."})
	for p := range replace {
		steps = append(steps, []string{"mod", "edit", "-dropreplace=" + p})
	}
	for _, s := range steps {
		if err := command(dir, "go", s...); err != nil {
			return err
		}
	}
	return nil
}

// published reports whether modPath@version is already in the registry's version list.
func published(site, modPath, version string) bool {
	escPath, err := module.EscapePath(modPath)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(site, "go", filepath.FromSlash(escPath), "@v", "list"))
	if err != nil {
		return false
	}
	return slices.Contains(strings.Fields(string(data)), version)
}

// publishModule writes one module version in the GOPROXY layout
// (<site>/go/<module path>/@v/{list,<v>.info,<v>.mod,<v>.zip}) and the go-import page
// (<site>/<path without host>/index.html) that points the go command to that tree.
func publishModule(site, dir, modPath, version string) error {
	escPath, err := module.EscapePath(modPath)
	if err != nil {
		return err
	}
	escVersion, err := module.EscapeVersion(version)
	if err != nil {
		return err
	}
	vdir := filepath.Join(site, "go", filepath.FromSlash(escPath), "@v")
	if err := os.MkdirAll(vdir, 0o755); err != nil {
		return err
	}

	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(vdir, escVersion+".mod"), mod, 0o644); err != nil {
		return err
	}

	info, err := json.Marshal(struct {
		Version string
		Time    time.Time
	}{version, time.Now().UTC()})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(vdir, escVersion+".info"), info, 0o644); err != nil {
		return err
	}

	zf, err := os.Create(filepath.Join(vdir, escVersion+".zip"))
	if err != nil {
		return err
	}
	if err := zip.CreateFromDir(zf, module.Version{Path: modPath, Version: version}, dir); err != nil {
		zf.Close()
		return err
	}
	if err := zf.Close(); err != nil {
		return err
	}

	if err := addToList(filepath.Join(vdir, "list"), version); err != nil {
		return err
	}

	page := fmt.Sprintf("<!DOCTYPE html>\n<meta name=\"go-import\" content=\"%s mod https://%s/go\">\n", modPath, registryHost)
	pageDir := filepath.Join(site, filepath.FromSlash(strings.TrimPrefix(modPath, registryHost+"/")))
	if err := os.MkdirAll(pageDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(pageDir, "index.html"), []byte(page), 0o644)
}

// setSpecInfo fills info.title and info.version, which the generator does not set
// from the release (title and version come from this tool, not from the proto files).
func setSpecInfo(file, title, version string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var spec map[string]any
	if err := json.Unmarshal(b, &spec); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	info, _ := spec["info"].(map[string]any)
	if info == nil {
		info = map[string]any{}
		spec["info"] = info
	}
	info["title"] = title
	info["version"] = version
	out, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, append(out, '\n'), 0o644)
}

// embedSpec puts the OpenAPI spec into the gateway package together with the contract version,
// so a gateway gets routes and their documentation from one dependency and they cannot drift apart.
func embedSpec(gwDir, spec, version string) error {
	b, err := os.ReadFile(spec)
	if err != nil {
		return err
	}
	name := filepath.Base(spec)
	if err := os.WriteFile(filepath.Join(gwDir, name), b, 0o644); err != nil {
		return err
	}
	pkg, err := goPackageName(gwDir)
	if err != nil {
		return err
	}
	src := fmt.Sprintf(`// Code generated by tools/release. DO NOT EDIT.

package %s

import _ "embed"

// Version is the contract version this package was generated from.
const Version = %q

// OpenAPISpec is the OpenAPI 3.1 specification of the REST API
// served by this package's handlers.
//
//go:embed %s
var OpenAPISpec []byte
`, pkg, version, name)
	return os.WriteFile(filepath.Join(gwDir, "openapi.go"), []byte(src), 0o644)
}

// goPackageName returns the package name used by the Go files in dir.
func goPackageName(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return "", err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "package "); ok {
				return strings.TrimSpace(name), nil
			}
		}
	}
	return "", fmt.Errorf("no Go package clause in %s", dir)
}

// publishSpec stores the spec at <site>/openapi/<cluster>/<version>.json for frontend code generation.
func publishSpec(site, cluster, version, spec string) error {
	dir := filepath.Join(site, "openapi", cluster)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(spec)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, version+".json"), b, 0o644)
}

// publishSchema stores a buf image of the cluster at <site>/schema/<cluster>/<version>.binpb:
// its proto files compiled with their imports and comments, so code generators (the npm
// package's protobuf-es schema) work from what the registry serves, without proto sources.
func publishSchema(site, cluster, version string) error {
	dir := filepath.Join(site, "schema", cluster)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	image := filepath.Join(dir, version+".binpb")
	return command(".", "go", "tool", "-modfile=tools/buf.mod", "buf", "build", "--path", protoRoot+"/"+cluster, "-o", image)
}

// addToList adds version to the @v/list file, keeping it sorted and free of duplicates.
func addToList(path, version string) error {
	var versions []string
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	versions = append(versions, strings.Fields(string(data))...)
	if !slices.Contains(versions, version) {
		versions = append(versions, version)
	}
	semver.Sort(versions)
	return os.WriteFile(path, []byte(strings.Join(versions, "\n")+"\n"), 0o644)
}

// command runs name with args in dir and streams its output.
func command(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

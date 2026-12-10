// Command release builds the packages of one contract cluster and lays them out
// as a static registry: a GOPROXY tree plus go-import pages.
//
//	go run ./tools/release -cluster content_admin -version v0.1.0 -out dist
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
	// Minimum Go version required from consumers of the generated modules.
	goVersion = "1.24"
)

func main() {
	cluster := flag.String("cluster", "", "contract cluster, e.g. content_admin")
	version := flag.String("version", "", "semantic version, e.g. v0.1.0")
	out := flag.String("out", "dist", "output directory: the root of the registry site")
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
		return fmt.Errorf("-version %q is not a canonical semantic version like v0.1.0", version)
	}

	if err := command(".", "go", "tool", "-modfile=tools/buf.mod", "buf", "generate"); err != nil {
		return fmt.Errorf("generate: %w", err)
	}

	modPath := registryHost + "/go/" + cluster
	dir := filepath.Join("gen", "go", cluster)
	if err := makeModule(dir, modPath); err != nil {
		return fmt.Errorf("module %s: %w", modPath, err)
	}
	if err := publishModule(site, dir, modPath, version); err != nil {
		return fmt.Errorf("publish %s@%s: %w", modPath, version, err)
	}
	log.Printf("built %s@%s into %s", modPath, version, site)
	return nil
}

// makeModule turns a directory of generated code into a Go module with the given path.
func makeModule(dir, modPath string) error {
	for _, f := range []string{"go.mod", "go.sum"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := command(dir, "go", "mod", "init", modPath); err != nil {
		return err
	}
	if err := command(dir, "go", "mod", "edit", "-go="+goVersion); err != nil {
		return err
	}
	return command(dir, "go", "mod", "tidy")
}

// publishModule writes one module version in the GOPROXY layout
// (<site>/go/<module path>/@v/{list,<v>.info,<v>.mod,<v>.zip}) and the go-import page
// (<site>/go/<cluster>/index.html) that points the go command to that tree.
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

// addToList adds version to the @v/list file, keeping it sorted and free of duplicates.
func addToList(path, version string) error {
	var versions []string
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, v := range strings.Fields(string(data)) {
		versions = append(versions, v)
	}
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

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package kubeconfig

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
)

const mine = `# mine, by hand
apiVersion: v1
kind: Config
preferences: {}
users: # out of order
- name: zoe
  user:
    exec: {command: login, args: ["--all"]}
- name: admin
  user:
    token: "007"
current-context: work # every day
contexts:
- context:
    cluster: work
    namespace: shop
    user: zoe
  name: work
- context: {cluster: home, user: admin}
  name: home
clusters:
- cluster:
    server: https://work.example
  name: work
# the one at home
- cluster:
    server: https://home.example
    x-unknown: [1, 2]
  name: home
`

func contexts(names ...string) []Context {
	var all []Context
	for _, n := range names {
		all = append(all, Context{Name: n, Namespace: "e2e", Server: "https://" + n + ".example", CA: []byte("ca"), Certificate: []byte("cert"), Key: []byte("key")})
	}
	return all
}

func write(t *testing.T, name, text string, mode fs.FileMode) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(f, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f, mode); err != nil {
		t.Fatal(err)
	}
	return f
}

func text(t *testing.T, f string) string {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func alone(t *testing.T, f string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f))
	if err != nil || len(entries) != 1 {
		t.Errorf("beside the kubeconfig there is %v, %v", entries, err)
	}
}

// TestThereAndBack: what was added can be used, and once it is removed the file is what it
// was, to the letter.
func TestThereAndBack(t *testing.T) {
	for name, was := range map[string]string{
		"by hand": mine,
		"indented": strings.NewReplacer("\n- ", "\n  - ", "\n  ", "\n    ").Replace("apiVersion: v1\nkind: Config\ncontexts:\n- name: work\n  context:\n    cluster: work\n    user: zoe\ncurrent-context: work\n") +
			"clusters: []\nusers: []\n",
		"json":  `{"kind": "Config", "apiVersion": "v1", "clusters": [], "contexts": [{"name": "work", "context": {"cluster": "work", "user": "zoe"}}], "users": [], "current-context": "work"}` + "\n",
		"empty": "apiVersion: v1\nkind: Config\nclusters: []\ncontexts: []\nusers: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := write(t, "config", was, 0o640)
			file, before, err := Add([]string{f}, contexts("demo", "demo-cell-a"))
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: "", false: "work"}[name == "empty"]; file != f || before != want {
				t.Errorf("it changed %s, and %q was the current context", file, before)
			}
			c, err := clientcmd.LoadFromFile(f)
			if err != nil {
				t.Fatalf("%v:\n%s", err, text(t, f))
			}
			if c.CurrentContext != "demo" || c.Contexts["demo-cell-a"].Namespace != "e2e" || c.Clusters["demo"].Server != "https://demo.example" ||
				string(c.AuthInfos["demo"].ClientKeyData) != "key" || string(c.Clusters["demo"].CertificateAuthorityData) != "ca" {
				t.Errorf("it is\n%s", text(t, f))
			}
			// Once more: nothing twice.
			again := text(t, f)
			if _, before, err := Add([]string{f}, contexts("demo", "demo-cell-a")); err != nil || before != "demo" || text(t, f) != again {
				t.Errorf("a second time: %v, %q\n%s", err, before, text(t, f))
			}
			if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o640 {
				t.Errorf("the mode is %v, %v", info.Mode(), err)
			}
			if err := Remove([]string{f}, []string{"demo", "demo-cell-a"}, before); err != nil {
				t.Fatal(err)
			}
			if got := text(t, f); got != was {
				t.Errorf("it was\n%s\nand is\n%s", was, got)
			}
			alone(t, f)
		})
	}
}

// TestNoFile: the file and its directory are made, for the user alone.
func TestNoFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), ".kube", "config")
	if _, _, err := Add([]string{f}, contexts("demo")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(f)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	if err := Remove([]string{f}, []string{"demo"}, ""); err != nil {
		t.Fatal(err)
	}
	if c, err := clientcmd.LoadFromFile(f); err != nil || len(c.Contexts)+len(c.Clusters)+len(c.AuthInfos) != 0 || c.CurrentContext != "" {
		t.Errorf("%v:\n%s", err, text(t, f))
	}
	if err := Remove([]string{filepath.Join(t.TempDir(), "none")}, []string{"demo"}, ""); err != nil {
		t.Errorf("without a file there is nothing to remove: %v", err)
	}
}

// TestCurrent: the context before comes back only if it is there, and one that the user chose
// meanwhile stays.
func TestCurrent(t *testing.T) {
	for _, c := range []struct{ chosen, before, want string }{
		{"demo", "home", "home"}, {"demo", "gone", ""}, {"demo", "", ""}, {"demo", "demo", ""}, {"home", "work", "home"},
	} {
		f := write(t, "config", mine, 0o600)
		if _, _, err := Add([]string{f}, contexts("demo")); err != nil {
			t.Fatal(err)
		}
		if err := edit(f, nil, func(x *config) error { x.setCurrent(c.chosen); return nil }); err != nil {
			t.Fatal(err)
		}
		if err := Remove([]string{f}, []string{"demo"}, c.before); err != nil {
			t.Fatal(err)
		}
		if got, err := current([]string{f}); err != nil || got != c.want {
			t.Errorf("%+v: %q, %v", c, got, err)
		}
	}
}

// TestSeveralFiles: as kubectl, it adds to the first file that is there. The context that was
// the current one may be in another.
func TestSeveralFiles(t *testing.T) {
	dir := t.TempDir()
	none, first, second := filepath.Join(dir, "none"), write(t, "first", "apiVersion: v1\nkind: Config\n", 0o600), write(t, "second", mine, 0o600)
	t.Setenv("KUBECONFIG", strings.Join([]string{none, first, "", second, first}, ":"))
	files, err := Files()
	if err != nil || strings.Join(files, " ") != strings.Join([]string{none, first, second}, " ") {
		t.Fatalf("%v, %v", files, err)
	}
	file, before, err := Add(files, contexts("demo"))
	if err != nil || file != first || before != "work" {
		t.Fatalf("%s, %q, %v", file, before, err)
	}
	if text(t, second) != mine {
		t.Errorf("the second file changed:\n%s", text(t, second))
	}
	if err := Remove(files, []string{"demo"}, before); err != nil {
		t.Fatal(err)
	}
	if got, err := current(files); err != nil || got != "work" || text(t, second) != mine || strings.Contains(text(t, first), currentContext) {
		t.Errorf("%q, %v:\n%s", got, err, text(t, first))
	}
	if _, err := os.Stat(none); err == nil {
		t.Error("the file that was not there is there")
	}
	// The user may have chosen it in another file than the one that has it.
	if _, _, err := Add(files, contexts("demo")); err != nil {
		t.Fatal(err)
	}
	for f, name := range map[string]string{first: "", second: "demo"} {
		if err := edit(f, nil, func(c *config) error { c.setCurrent(name); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := Remove(files, []string{"demo"}, "home"); err != nil {
		t.Fatal(err)
	}
	if got, err := current(files); err != nil || got != "home" {
		t.Errorf("%q, %v:\n%s", got, err, text(t, second))
	}
	t.Setenv("KUBECONFIG", "")
	t.Setenv("HOME", dir)
	if files, err := Files(); err != nil || len(files) != 1 || files[0] != filepath.Join(dir, ".kube", "config") {
		t.Errorf("%v, %v", files, err)
	}
}

// TestLeftAlone: a link stays one, and a file that is none of kubectl's or that somebody else
// changes is not touched.
func TestLeftAlone(t *testing.T) {
	f := write(t, "config", mine, 0o600)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(f, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Add([]string{link}, contexts("demo")); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != f || !strings.Contains(text(t, f), "demo.example") {
		t.Errorf("the link leads to %q, %v", to, err)
	}
	for _, bad := range []string{"- a list\n", "clusters: {a: b}\n", "a: b: c\n"} {
		f := write(t, "config", bad, 0o600)
		if _, _, err := Add([]string{f}, contexts("demo")); err == nil || text(t, f) != bad {
			t.Errorf("%q: %v, and it is %q", bad, err, text(t, f))
		}
		alone(t, f)
	}
	f = write(t, "config", mine, 0o600)
	lockTimeout = 0
	if err := os.WriteFile(f+".lock", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Add([]string{f}, contexts("demo")); err == nil || !strings.Contains(err.Error(), ".lock") || text(t, f) != mine {
		t.Errorf("under another's lock: %v", err)
	}
	if _, err := os.Stat(f + ".lock"); err != nil {
		t.Errorf("another's lock is gone: %v", err)
	}
}

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCustomRepoSandbox(t *testing.T) {
	for _, tool := range []string{"bwrap", "bsdtar", "repo-add", "pacman"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sandbox := func(script string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "bwrap", "--unshare-all", "--uid", "0", "--gid", "0", "--die-with-parent",
			"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib", "/lib64",
			"--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp", "--chdir", "/tmp", "--clearenv", "--setenv", "PATH", "/usr/bin",
			"--setenv", "HOME", "/tmp", "--setenv", "LC_ALL", "C", "/bin/bash", "-euc", script)
		return cmd.CombinedOutput()
	}
	if out, err := sandbox("true"); err != nil {
		if strings.Contains(string(out), "namespace") || strings.Contains(string(out), "Operation not permitted") || strings.Contains(string(out), "Permission denied") {
			t.Skipf("user namespaces unavailable: %s", out)
		}
		t.Fatalf("sandbox probe: %v: %s", err, out)
	}
	out, err := sandbox(`
mkdir -p /etc /var/lib/pacman /var/cache/pacman/pkg /var/log
echo 'root:x:0:0:root:/tmp:/bin/bash' >/etc/passwd
cat >/etc/pacman.conf <<'CONF'
[options]
Architecture = auto
SigLevel = Never
[my-custom.repo_1]
Server = file:///tmp
[extra]
Server = file:///tmp
CONF
for version in 1 2 3; do
 cat >.PKGINFO <<INFO
pkgname = demo
pkgver = $version-1
pkgdesc = sandbox
arch = any
size = 0
INFO
 bsdtar -cf demo-$version-1-any.pkg.tar .PKGINFO
done
repo-add my-custom.repo_1.db.tar.gz demo-2-1-any.pkg.tar
repo-add extra.db.tar.gz demo-3-1-any.pkg.tar
pacman -Sy
pacman -U --dbonly --noconfirm demo-1-1-any.pkg.tar
echo ===
pacman -Sl
echo ===
pacman -Qq
echo ===
pacman -Qu
echo ===
pacman -Si -- my-custom.repo_1/demo
pacman -Sp --print-format '%r/%n=%v' -- extra/demo
`)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// Feed the real database snapshots through the same loaders the UI uses.
	sections := strings.Split(string(out), "===\n")
	if len(sections) != 5 {
		t.Fatalf("unexpected output: %s", out)
	}
	runner := &MockCommandRunner{RunFunc: func(name string, args ...string) ([]byte, error) {
		switch args[0] {
		case "-Sl":
			return []byte(sections[1]), nil
		case "-Qq":
			return []byte(sections[2]), nil
		case "-Qm":
			return nil, nil // only demo is installed, and it is a sync package
		case "-Qu":
			return []byte(sections[3]), nil
		default:
			t.Fatalf("unexpected command: %s %v", name, args)
			return nil, nil
		}
	}}
	repos := loadRepoPackages(runner)().(repoPackagesMsg)
	if repos.err != nil || len(repos.packages) != 2 || repos.packages[0].String() != "my-custom.repo_1/demo" || repos.packages[1].String() != "extra/demo" || !repos.packages[0].Installed {
		t.Fatalf("discovery: %+v", repos)
	}
	cfg := DefaultConfig()
	updates := checkUpdates(&cfg, runner)().(updateCheckMsg)
	if updates.err != nil || len(updates.packages) != 1 || updates.packages[0].String() != "my-custom.repo_1/demo" || updates.packages[0].Version != "1-1 -> 2-1" {
		t.Fatalf("updates: %+v", updates)
	}
	info := strings.Join(strings.Fields(sections[4]), " ")
	if !strings.Contains(info, "Repository : my-custom.repo_1 Name : demo Version : 2-1") || !strings.HasSuffix(info, "extra/demo=3-1") {
		t.Fatalf("qualified targets: %s", info)
	}
}

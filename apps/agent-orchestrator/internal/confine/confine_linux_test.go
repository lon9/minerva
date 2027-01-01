package confine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	Main()
	os.Exit(m.Run())
}

// confined runs a shell script and returns what it printed. Some systems let no ordinary user make
// namespaces: TEST_CONFINE=1 makes that a failure instead of a skip.
func confined(t *testing.T, spec Spec, script string) string {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("Command refuses root")
	}
	spec.Program = "/bin/sh"
	out, err := run(t, spec, "true")
	if err != nil {
		if os.Getenv("TEST_CONFINE") == "" {
			t.Skipf("no namespaces here: %v: %s", err, out)
		}
		t.Fatalf("%v: %s", err, out)
	}
	out, err = run(t, spec, script)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return out
}

func run(t *testing.T, spec Spec, script string) (string, error) {
	t.Helper()
	cmd, err := Command(context.Background(), spec, "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = spec.Dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestTheProgramSeesItsDirectoryAndNoOther(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	secret := filepath.Join(other, "secret")
	if err := os.WriteFile(secret, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := confined(t, Spec{Dir: dir}, "pwd; echo kept > made; cat '"+secret+"' 2>&1; ls -d /repo /var /home /root /run 2>/dev/null; echo end")

	if !strings.HasPrefix(out, dir+"\n") || strings.Contains(out, "sentinel") || !strings.Contains(out, "No such file") {
		t.Errorf("output = %q", out)
	}
	if after := strings.SplitN(out, "No such file or directory\n", 2); len(after) != 2 || after[1] != "end\n" {
		t.Errorf("the program saw more than it should: %q", out)
	}
	if kept, err := os.ReadFile(filepath.Join(dir, "made")); err != nil || string(kept) != "kept\n" {
		t.Errorf("what the program wrote = %q, %v", kept, err)
	}
}

func TestTheProgramSeesNoOtherProcess(t *testing.T) {
	application := exec.Command("sleep", "60")
	application.Env = []string{"GITHUB_TOKEN=sentinel"}
	if err := application.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = application.Process.Kill(); _ = application.Wait() }()

	out := confined(t, Spec{Dir: t.TempDir()}, "cat /proc/[0-9]*/environ | tr '\\0' '\\n'; echo; ls -d /proc/"+strconv.Itoa(application.Process.Pid)+" 2>&1; echo $$")

	if strings.Contains(out, "sentinel") || !strings.Contains(out, "PATH=") || !strings.HasSuffix(out, "\n1\n") {
		t.Errorf("output = %q", out)
	}
}

func TestTheProgramHasNoPrivileges(t *testing.T) {
	out := confined(t, Spec{Dir: t.TempDir()}, "id -u; grep -E 'Cap(Inh|Eff)|NoNewPrivs' /proc/self/status; umount /proc 2>/dev/null && echo unmounted; true")

	if want := strconv.Itoa(os.Getuid()) + "\nCapInh:\t0000000000000000\nCapEff:\t0000000000000000\nNoNewPrivs:\t1\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestTheProgramInheritsNoOpenFile(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	spec := Spec{Dir: t.TempDir()}
	confined(t, spec, "true")
	spec.Program = "/bin/sh"
	cmd, err := Command(context.Background(), spec, "-c", "ls /proc/self/fd/3 2>/dev/null; echo end")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir, cmd.ExtraFiles = spec.Dir, []*os.File{w}

	// ls itself has the directory open as 3 if that is free.
	if out, err := cmd.Output(); err != nil || strings.Contains(string(out), "pipe") || string(out) != "end\n" {
		t.Errorf("output = %q, %v", out, err)
	}
}

func TestMoreDirectoriesCanBeShown(t *testing.T) {
	shown := t.TempDir()
	if err := os.WriteFile(filepath.Join(shown, "file"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}

	if out := confined(t, Spec{Dir: t.TempDir(), Show: []string{shown}}, "cat '"+shown+"/file'"); out != "content" {
		t.Errorf("output = %q", out)
	}
}

func TestAMissingProgramIsReported(t *testing.T) {
	if _, err := Command(context.Background(), Spec{Program: "no-such-program", Dir: t.TempDir()}); err == nil {
		t.Error("no error")
	}
}

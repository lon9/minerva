package vultrha_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const webhookURL = "https://discord.com/api/webhooks/1/test-secret"

// outsideRun is outside/install.sh with a stub ssh, which keeps its arguments and what it is sent.
type outsideRun struct {
	dir, state string
	env        []string
}

func newOutsideRun(t *testing.T, outputs string) outsideRun {
	t.Helper()
	files, err := filepath.Glob("outside/*")
	if err != nil || len(files) == 0 {
		t.Fatalf("outside/: %v %v", files, err)
	}
	for _, f := range files { // so that the test cache sees edits
		if _, err := os.ReadFile(f); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	r := outsideRun{dir: dir, state: filepath.Join(dir, "state")}
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("bin/ssh", `#!/bin/sh
echo "$*" >>`+dir+`/ssh-args
cat >`+dir+`/sent.tar
`)
	r.env = append(os.Environ(),
		"PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
		"MINERVA_MC_STATE="+r.state,
		"MINERVA_MC_OUTPUTS="+write("outputs.json", outputs),
		"OUTSIDE_CERT_FILE="+write("tls.crt", "cert"),
		"OUTSIDE_KEY_FILE="+write("tls.key", "key"),
		"ALERTMANAGER_WEBHOOK_URL="+webhookURL,
	)
	return r
}

func (r outsideRun) run(extraEnv ...string) (string, error) {
	cmd := exec.Command("bash", "outside/install.sh")
	cmd.Env = append(append([]string{}, r.env...), extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r outsideRun) sent(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("tar", "-xOf", filepath.Join(r.dir, "sent.tar"), "./"+name).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v %s", name, err, out)
	}
	return string(out)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const outsideOutputs = `{"platform_domain":{"value":"ha.example.com"},
"outside":{"value":{"host":"backup.ha.example.com","ssh":"ubuntu@198.51.100.9","public_ip":"198.51.100.9"}}}`

func TestOutsideInstallMakesOneKeyForEachBucketAndKeepsThem(t *testing.T) {
	r := newOutsideRun(t, outsideOutputs)

	// Act
	out, err := r.run()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	keys := map[string]string{}
	for _, name := range []string{"postgres-backup.env", "etcd-backup.env", "backup-destination.env"} {
		path := filepath.Join(r.state, "outside", name)
		keys[name] = readFile(t, path)
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", name, info.Mode().Perm())
		}
	}
	if out, err := r.run(); err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}

	// Assert
	seen := map[string]bool{}
	for name, content := range keys {
		if seen[content] || !strings.Contains(content, "ACCESS_KEY_ID=") || !strings.Contains(content, "ACCESS_SECRET_KEY=") {
			t.Errorf("%s is not a key of its own", name)
		}
		seen[content] = true
		if readFile(t, filepath.Join(r.state, "outside", name)) != content {
			t.Errorf("%s changed on the second run: the cluster still holds the first key", name)
		}
	}
}

func TestOutsideInstallPutsNoSecretInAProcessListOrOnTheScreen(t *testing.T) {
	r := newOutsideRun(t, outsideOutputs)
	out, err := r.run()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	args := readFile(t, filepath.Join(r.dir, "ssh-args"))
	secrets := []string{webhookURL}
	for _, name := range []string{"admin.env", "postgres-backup.env", "etcd-backup.env", "backup-destination.env"} {
		_, secret, _ := strings.Cut(readFile(t, filepath.Join(r.state, "outside", name)), "ACCESS_SECRET_KEY=")
		secrets = append(secrets, strings.TrimSpace(secret))
	}
	for _, s := range secrets {
		if s == "" || strings.Contains(args, s) || strings.Contains(out, s) {
			t.Error("a secret is empty, in ssh's arguments or on the screen")
		}
	}
	if !strings.Contains(args, "ubuntu@198.51.100.9") {
		t.Errorf("ssh %s", args)
	}
}

func TestOutsideInstallPublishesOnlyTheProxy(t *testing.T) {
	r := newOutsideRun(t, outsideOutputs)
	if out, err := r.run(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := strings.Count(r.sent(t, "compose.yaml"), "ports:"); n != 1 {
		t.Errorf("%d services publish a port, want the proxy alone", n)
	}
	for _, name := range []string{"Caddyfile", "gatus.yaml", "s3.json", "buckets.sh"} {
		if body := r.sent(t, name); strings.Contains(body, "@@") {
			t.Errorf("%s has a value that was not filled in:\n%s", name, body)
		}
	}
	if !strings.Contains(r.sent(t, "gatus.yaml"), "https://console.ha.example.com/") {
		t.Error("the console is not watched")
	}
}

func TestOutsideInstallRefusesWhatItCannotUse(t *testing.T) {
	for name, tc := range map[string]struct{ outputs, env, want string }{
		"no outside server": {`{"outside":{"value":null}}`, "", "outside = true"},
		"no webhook":        {outsideOutputs, "ALERTMANAGER_WEBHOOK_URL=", "ALERTMANAGER_WEBHOOK_URL"},
		"not Discord":       {outsideOutputs, "ALERTMANAGER_WEBHOOK_URL=https://hooks.slack.com/services/x", "Discord"},
		"no certificate":    {outsideOutputs, "OUTSIDE_CERT_FILE=/nonexistent", "/nonexistent"},
		"a wrong lock":      {outsideOutputs, "OUTSIDE_LOCK_DAYS=0", "OUTSIDE_LOCK_DAYS"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newOutsideRun(t, tc.outputs)
			out, err := r.run(tc.env)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Errorf("err %v, want a message with %q:\n%s", err, tc.want, out)
			}
			if _, err := os.Stat(filepath.Join(r.dir, "ssh-args")); err == nil {
				t.Error("it touched the server first")
			}
		})
	}
}

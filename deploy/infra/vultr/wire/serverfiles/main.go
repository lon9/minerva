// Command serverfiles writes to stdout, as a tar archive to extract at /, what one of several k3s
// servers needs before k3s is installed (pkg/k3snode). The cluster token comes from stdin.
package main

import (
	"archive/tar"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/lon9/minerva/pkg/k3snode"
)

const installPath = "/usr/local/sbin/minerva-k3s-install"

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "serverfiles:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := flag.NewFlagSet("serverfiles", flag.ContinueOnError)
	name := flags.String("name", "", "node name")
	apiHost := flags.String("api-host", "", "name of the kube-apiserver")
	ip := flags.String("ip", "", "this server's address")
	ips := flags.String("servers", "", "every server's address, comma separated")
	join := flags.String("join", "", "address of a running server; empty starts the cluster")
	if err := flags.Parse(args); err != nil {
		return err
	}
	token, err := io.ReadAll(stdin)
	if err != nil {
		return fmt.Errorf("read the token: %w", err)
	}
	files, err := k3snode.Files(k3snode.Params{
		NodeName: *name, APIHost: *apiHost, ClusterID: "platform", CiliumVersion: k3snode.CiliumVersion,
		Servers: &k3snode.Servers{NodeIP: *ip, IPs: strings.Split(*ips, ","), JoinIP: *join, Token: strings.TrimSpace(string(token))},
	})
	if err != nil {
		return err
	}
	return archive(stdout, append(files, k3snode.File{Path: installPath, Mode: "0700", Content: k3snode.InstallScript()}))
}

func archive(out io.Writer, files []k3snode.File) error {
	w := tar.NewWriter(out)
	for _, f := range files {
		mode, err := strconv.ParseInt(f.Mode, 8, 64)
		if err != nil {
			return fmt.Errorf("mode of %s: %w", f.Path, err)
		}
		if err := w.WriteHeader(&tar.Header{Name: strings.TrimPrefix(f.Path, "/"), Mode: mode, Size: int64(len(f.Content))}); err != nil {
			return fmt.Errorf("write %s: %w", f.Path, err)
		}
		if _, err := w.Write(f.Content); err != nil {
			return fmt.Errorf("write %s: %w", f.Path, err)
		}
	}
	return w.Close()
}

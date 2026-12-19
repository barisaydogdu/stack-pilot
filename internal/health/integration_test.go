package health

import (
	"context"
	"crypto/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Opt in with paths to binaries, never a connection string or existing port.
func TestDisposableServers(t *testing.T) {
	for _, kind := range []string{"POSTGRES", "REDIS", "VALKEY", "RABBITMQ"} {
		t.Run(kind, func(t *testing.T) {
			binary := os.Getenv("STACKPILOT_TEST_" + kind)
			if binary == "" {
				t.Skip("No disposable server binary selected")
			}
			if !filepath.IsAbs(binary) {
				t.Fatal("Use absolute server binary paths")
			}
			root := t.TempDir()
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			target := fixture(listener.Addr(), "redis")
			port := strconv.Itoa(target.Address.Port)
			listener.Close()
			target.Secret = "STACKPILOT_HEALTH_FIXTURE"
			secret := rand.Text()
			t.Setenv(target.Secret, secret)
			env := []string{"HOME=" + root, "PATH=" + os.Getenv("PATH"), "LD_LIBRARY_PATH=" + os.Getenv("LD_LIBRARY_PATH"), "LANG=C"}
			var args []string
			switch kind {
			case "POSTGRES":
				target.Type = "postgresql"
				target.Username = "probe"
				target.Database = "postgres"
				pw := filepath.Join(root, "pw")
				if err = os.WriteFile(pw, []byte(secret+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				init := exec.CommandContext(ctx, filepath.Join(filepath.Dir(binary), "initdb"), "-D", root+"/data", "-U", "probe", "--auth=scram-sha-256", "--pwfile="+pw, "--no-sync")
				init.Env = env
				if out, err := init.CombinedOutput(); err != nil {
					t.Fatalf("%s %v", out, err)
				}
				args = []string{"-D", root + "/data", "-p", port, "-h", "127.0.0.1", "-k", root}
			case "RABBITMQ":
				freePort := func() string {
					l, e := net.Listen("tcp", "127.0.0.1:0")
					if e != nil {
						t.Fatal(e)
					}
					defer l.Close()
					return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
				}
				epmdPort := freePort()
				distPort := freePort()
				epmd := exec.CommandContext(ctx, "epmd", "-address", "127.0.0.1", "-port", epmdPort)
				epmd.Env = env
				if err = epmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer func() { epmd.Process.Kill(); epmd.Wait() }()
				target.Type = "amqp"
				target.Username = "probe"
				target.Timeout = 2000
				conf := "listeners.tcp.1 = 127.0.0.1:" + port + "\ndefault_user = probe\ndefault_pass = " + secret + "\ndistribution.listener.interface = 127.0.0.1\n"
				if err = os.WriteFile(root+"/rabbitmq.conf", []byte(conf), 0600); err != nil {
					t.Fatal(err)
				}
				env = append(env, "RABBITMQ_CONFIG_FILE="+root+"/rabbitmq.conf", "RABBITMQ_NODENAME=sp"+rand.Text()+"@localhost", "RABBITMQ_MNESIA_BASE="+root+"/db", "RABBITMQ_LOG_BASE="+root, "RABBITMQ_PID_FILE="+root+"/rabbit.pid", "RABBITMQ_ENABLED_PLUGINS_FILE="+root+"/plugins", "RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS=+S 2:2", "ERL_EPMD_ADDRESS=127.0.0.1", "ERL_EPMD_PORT="+epmdPort, "RABBITMQ_DIST_PORT="+distPort, "RABBITMQ_CONF_ENV_FILE="+root+"/env", "ERL_FLAGS=-start_epmd false")
			default:
				target.Database = "1"
				if err = os.WriteFile(root+"/server.conf", []byte("requirepass "+secret+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				args = []string{root + "/server.conf", "--bind", "127.0.0.1", "--port", port, "--save", "", "--appendonly", "no"}
			}
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = root
			cmd.Env = env
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				timer := time.AfterFunc(5*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
				cmd.Wait()
				timer.Stop()
			}()
			for {
				result := Probe(ctx, target)
				if result.State == "healthy" {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(result)
				case <-time.After(100 * time.Millisecond):
				}
			}
			t.Setenv(target.Secret, rand.Text())
			if r := Probe(ctx, target); r.State == "healthy" {
				t.Fatal("invalid credentials accepted")
			}
		})
	}
}

# Installation guide

This guide takes a new Linux computer to a running StackPilot. Copy the commands in order. Expect most of the time to go into downloads.

There is no installer package yet. StackPilot runs from its source folder.

## What you need

- Ubuntu or Fedora on a 64-bit Intel, AMD or ARM processor. Windows and macOS are not supported.
- A normal user account. Do not run StackPilot with `sudo` or as root. Only step 1 needs `sudo`.
- An internet connection during installation. StackPilot works offline afterwards.
- Access to the [repository](https://github.com/barisaydogdu/stack-pilot). While it is private, ask its owner to add your GitHub account.

Docker is optional.

## 1. Install the basic tools

Ubuntu:

```sh
sudo apt update && sudo apt install -y git make curl
```

Fedora:

```sh
sudo dnf install -y git make curl
```

## 2. Install Go

StackPilot needs Go 1.26.3 or newer. Check first. If this prints a suitable version, go to step 3.

```sh
go version
```

Otherwise install the official release into your home directory.

```sh
GO_VERSION=1.26.12
case "$(uname -m)" in aarch64) ARCH=arm64 ;; *) ARCH=amd64 ;; esac
curl -fLo /tmp/go.tar.gz "https://go.dev/dl/go${GO_VERSION}.linux-${ARCH}.tar.gz"
mkdir -p ~/.local/stackpilot-tools
tar -C ~/.local/stackpilot-tools -xzf /tmp/go.tar.gz
echo 'export PATH="$HOME/.local/stackpilot-tools/go/bin:$PATH"' >> ~/.bashrc
source ~/.bashrc
go version
```

The last command must print the version. If you use Zsh, replace `~/.bashrc` with `~/.zshrc`. See [other Go downloads](https://go.dev/dl/).

## 3. Install Node.js

StackPilot is tested with Node.js 24, which includes npm. Check first.

```sh
node --version
```

If the command is missing or prints a version below 24, install it with [nvm](https://github.com/nvm-sh/nvm).

```sh
curl -fo- https://raw.githubusercontent.com/nvm-sh/nvm/v0.42.0/install.sh | bash
```

Close the terminal, open a new one, then run:

```sh
nvm install 24
node --version
```

## 4. Download StackPilot

```sh
cd ~
git clone -b development https://github.com/barisaydogdu/stack-pilot.git
cd stack-pilot
```

Keep `-b development`. The default branch can be several versions behind.

If GitHub asks for a password, it expects a personal access token. Signing in with the [GitHub CLI](https://cli.github.com/) is easier.

## 5. Install and start

```sh
make setup
make dev
```

`make setup` downloads the dependencies and is needed once. npm may print a warning about an esbuild install script. You can ignore it. `make dev` builds and starts StackPilot. It is ready when you see both of these lines:

```text
"msg":"StackPilot listening","address":"127.0.0.1:9473"
➜  Local:   http://127.0.0.1:5173/
```

Leave this terminal open. StackPilot stops when you close it.

## 6. Open it in your browser

1. Open <http://127.0.0.1:5173/workspaces>.
2. StackPilot asks for a local token. Print it in a **second** terminal:

   ```sh
   cat "${XDG_CONFIG_HOME:-$HOME/.config}/stackpilot/api-token"
   ```

3. Paste the token and unlock. Each new browser tab asks once.

Treat the token like a password. It allows running commands as your user.

You are done. Create a workspace, then follow [Register a project](../README.md#register-a-project).

## Everyday use

| Task | Command, inside the `stack-pilot` folder |
| --- | --- |
| Start | `make dev` |
| Stop | Press Ctrl+C in its terminal. Services started by StackPilot stop too |
| Update | Stop it, then `git pull && make setup && make dev` |

Your data is stored outside the source folder, so an update keeps it. Back up `~/.local/share/stackpilot` before a large update, while StackPilot is stopped.

## If something goes wrong

| Message or symptom | Solution |
| --- | --- |
| `go: command not found` or `node: command not found` | Open a new terminal. If it stays, repeat step 2 or 3 |
| `go.mod requires go >= 1.26.3` | An older Go is used. Run `which go`, then repeat step 2 |
| `vite.js` or a module cannot be found | Run `make setup` |
| `Port 5173 is already in use` | Another development server or StackPilot is running. Stop it. This port is fixed |
| `address already in use` for 9473 | Choose another port: `STACKPILOT_PORT=9480 make dev` |
| `Repository not found` while cloning | Your GitHub account has no access, or you are not signed in |
| The token is rejected | Copy the whole line again, without spaces |
| A project folder cannot be selected | Folders outside your home directory need [permission at startup](../README.md#register-a-project) |
| A service cannot find `npm`, `go` or another tool | Start StackPilot from a terminal where that command works |
| No system keyring is available | Use session-only secrets. See [secrets](environment-management.md#secrets) |

## Uninstall

Stop StackPilot. If you saved secrets in the system keyring, delete them in the app first. The commands below permanently delete StackPilot's workspaces and settings. Your own projects are not touched.

```sh
rm -rf ~/stack-pilot
rm -rf ~/.config/stackpilot ~/.cache/stackpilot ~/.local/share/stackpilot
```

If you installed Go in step 2, you can also delete `~/.local/stackpilot-tools` and its line in `~/.bashrc`.

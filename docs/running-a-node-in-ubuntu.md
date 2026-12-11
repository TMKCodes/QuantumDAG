# Running a QDAG Node on Ubuntu 24.04

This guide walks a Linux newcomer through setting up and running a **QDAG** node on **Ubuntu 24.04**. By the end you will have a node running reliably under its own user account, managed either by a `screen` session or a `systemd` service.

---

## 1. Create a Dedicated Linux User

Running node software under its own account is a good security habit. It limits what the process can access if something goes wrong.

```bash
sudo adduser qdag
```

You will be prompted for a password and a few optional details (full name, phone number, etc.). Press **Enter** to skip the optional fields.

Switch to the new user:

```bash
su - qdag
```

All remaining commands in this guide should be run **as the `qdag` user** unless stated otherwise.

---

## 2. Identify Your CPU Architecture

QDAG provides separate builds for different CPU types. Run the following to check yours:

```bash
uname -m
```

| Output       | Architecture | Release to download |
|--------------|--------------|---------------------|
| `x86_64`     | AMD / Intel  | **AMD64**           |
| `aarch64`    | ARM 64-bit   | **AARCH64**         |

---

## 3. Download the Correct Release

Use `wget` to download the matching archive directly to your home directory.

**AMD64 (x86\_64):**

```bash
wget -P ~/ https://github.com/QuantumDAG/QDAG/releases/download/v1.7.0/QDAG-1.7.0-linux-amd64.tar.gz
```

**AARCH64 (arm64):**

```bash
wget -P ~/ https://github.com/QuantumDAG/QDAG/releases/download/v1.7.0/QDAG-1.7.0-linux-aarch64.tar.gz
```

---

## 4. Extract QDAG into `~/bin/`

Create the `bin` directory if it does not already exist, then extract the archive into it:

```bash
mkdir -p ~/bin
tar -xzf ~/QDAG-1.7.0-linux-amd64.tar.gz -C ~/bin/
```

> **Note:** Replace `amd64` with `aarch64` in the filename above if you downloaded the AARCH64 release.

Make the binary executable:

```bash
chmod +x ~/bin/QDAG
```

Verify it is in place:

```bash
ls -lh ~/bin/QDAG
```

---

## 5. Run QDAG

The minimum command to start a node is:

```bash
~/bin/QDAG --saferpc --rpclisten=127.0.0.1:44410
```

`--rpclisten=127.0.0.1:44410` keeps RPC on IPv4 loopback. By default, RPC listens only on IPv4 and IPv6
loopback. RPC has no authentication.

To allow specific remote clients, use `--rpcallowip` with comma-separated IP addresses or CIDR networks:

```bash
~/bin/QDAG --saferpc --rpcallowip=192.168.1.0/24,203.0.113.7
```

Bare IPv4 addresses mean `/32`; bare IPv6 addresses mean `/128`. Loopback is always allowed. Setting
`--rpcallowip` opens the IPv4 wildcard listener (`0.0.0.0`) and rejects RPC connections whose source IP is not
loopback or in the list. IPv6 entries also open the IPv6 wildcard listener (`[::]`). Because RPC has no
authentication, use a firewall to restrict exposure too. QDAG checks the source address it sees, so a proxy or
NAT may cause it to see the proxy or translated address instead of the original client.

`--saferpc` disables selected administrative methods (such as `ShutDown`, `Ban`, `Unban` and `AddPeer`) and
restricts some expensive queries. It does not bind localhost, authenticate callers, or make RPC read-only:
`SubmitBlock` and `SubmitTransaction`, for example, stay available.

---

## 6. Running QDAG in a `screen` Session

`screen` lets you run QDAG in a terminal session that stays alive after you disconnect from SSH.

Install `screen` if it is not already present (run this as a sudo-capable user):

```bash
sudo apt install screen
```

Start a named screen session:

```bash
screen -S qdag
```

Inside the screen session, start QDAG:

```bash
~/bin/QDAG --saferpc --rpclisten=127.0.0.1:44410
```

To **detach** from the session while leaving QDAG running, press:

```
Ctrl + A, then D
```

To **reattach** later and see the live output:

```bash
screen -r qdag
```

To **list** all running screen sessions:

```bash
screen -ls
```

---

## 7. Running QDAG as a `systemd` Service

A `systemd` service starts QDAG automatically at boot and restarts it if it crashes. This is the recommended approach for a long-running node.

### 7.1 Create the Service File

> **Note:** This step requires `sudo` and must be run as your regular admin user, not as `qdag`.

```bash
sudo nano /etc/systemd/system/qdag.service
```

Paste the following content:

```ini
[Unit]
Description=QDAG Node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=qdag
ExecStart=/home/qdag/bin/QDAG --saferpc --rpclisten=127.0.0.1:44410
Restart=on-failure
RestartSec=5s
# Allow more than QDAG's 2-minute component-stop timeout, plus database close time.
TimeoutStopSec=300

[Install]
WantedBy=multi-user.target
```

Save and close the file (`Ctrl + O`, then `Ctrl + X` in nano).

### 7.2 Enable and Start the Service

Reload the systemd configuration so it picks up the new file:

```bash
sudo systemctl daemon-reload
```

Enable the service to start automatically at boot:

```bash
sudo systemctl enable qdag
```

Start the service now:

```bash
sudo systemctl start qdag
```

Check that it is running:

```bash
sudo systemctl status qdag
```

---

## 8. Inspecting Logs

### systemd / journalctl

When QDAG is running as a `systemd` service, all output is captured by the system journal.

View the most recent log entries:

```bash
journalctl -u qdag -n 100
```

Follow the log in real time (like `tail -f`):

```bash
journalctl -u qdag -f
```

Show logs from the current boot only:

```bash
journalctl -u qdag -b
```

### screen session

If QDAG is running inside a `screen` session, reattach to it to see the live output:

```bash
screen -r qdag
```

Scroll up through the buffer with `Ctrl + A`, then `[`. Press `Q` to exit scroll mode.

---

## Summary

| Step | Command |
|------|---------|
| Create user | `sudo adduser qdag` |
| Check architecture | `uname -m` |
| Download release | `wget -P ~/ <url>` |
| Extract to `~/bin/` | `tar -xzf ~/QDAG-*.tar.gz -C ~/bin/` |
| Run manually | `~/bin/QDAG --saferpc --rpclisten=127.0.0.1:44410` |
| Run in screen | `screen -S qdag` then `~/bin/QDAG --saferpc --rpclisten=127.0.0.1:44410` |
| Enable as service | `sudo systemctl enable --now qdag` |
| Follow logs (systemd) | `journalctl -u qdag -f` |
| Reattach to screen | `screen -r qdag` |

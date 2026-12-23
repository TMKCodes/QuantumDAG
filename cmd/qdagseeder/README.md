# qdagseeder

`qdagseeder` helps new nodes find their first peers. It crawls the P2P network, keeps a list of
the nodes that answer, and hands out a random selection of them over DNS and, optionally, gRPC.
A `qdag` node asks a seeder when it knows too few peers.

A node is served only if it:

- completed the P2P handshake for this network, with the current protocol version, in the last hour,
- has a public address, and
- listens on the network's default port (44411 on mainnet, 44413 on testnet). Neither kind of seeding
  tells a node which port to use, so nodes on other ports are crawled but never served.

The seeder does not check whether a node is synced.

## Build

```bash
go build -o qdagseeder ./cmd/qdagseeder
```

## Set up DNS

You need a server with a public IP address and a domain. In this example the server is `203.0.113.5` and
the seed is `seed.example.com`. Add two records at the domain's DNS provider:

```
ns-seed.example.com.   A    203.0.113.5
seed.example.com.      NS   ns-seed.example.com.
```

The second record sends every query for `seed.example.com` to the seeder. The name server's own name
must not be inside the seed's zone: `ns.seed.example.com` is refused. If you add an AAAA record for the name
server, the seeder must be reachable over IPv6 too.

Open port 53 in the firewall for **both UDP and TCP**.

## Run

```bash
qdagseeder --host=seed.example.com --nameserver=ns-seed.example.com --addpeer=<node address>
qdagseeder --testnet --host=testnet-seed.example.com --nameserver=ns-seed.example.com --addpeer=<node address>
```

`--addpeer` is where the crawl starts. It is needed on the first run; later runs continue from the saved
list, but keeping it lets the seeder find the network again after a long outage. The peer can be a node on the
same machine (`--addpeer=127.0.0.1`).

Port 53 needs privileges on Linux. Instead of running as root, allow the program to bind it:

```bash
sudo setcap cap_net_bind_service=+ep ./qdagseeder
```

On systems where `systemd-resolved` already holds port 53 on the loopback address, listen on the public address
only: `--dns-listen=203.0.113.5:53`.

Mainnet and testnet need one seeder process each. Port 53 can be shared only by giving each process its own
IP address.

### As a service

On Linux with systemd, copy the program to `/usr/local/bin` and save this as
`/etc/systemd/system/qdagseeder.service`. It gives the seeder the right to use port 53, so `setcap` is not
needed:

```ini
[Unit]
Description=QuantumDAG seeder
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/qdagseeder --appdir=/var/lib/qdagseeder --host=seed.example.com --nameserver=ns-seed.example.com --addpeer=<node address>
DynamicUser=yes
StateDirectory=qdagseeder
AmbientCapabilities=CAP_NET_BIND_SERVICE
Restart=on-failure
RestartSec=10

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now qdagseeder
journalctl -u qdagseeder -f
```

### Options

| Flag | Default | Meaning |
|---|---|---|
| `--host`, `-H` | none | The seed's host name. Without it DNS is off |
| `--nameserver`, `-n` | none | This server's host name, as in the NS record |
| `--addpeer`, `-a` | none | Node to start crawling from, `host` or `host:port`; may be repeated |
| `--dns-listen`, `-l` | `:53` | Address to answer DNS on, UDP and TCP |
| `--grpc-listen` | off | Address to answer gRPC on |
| `--appdir`, `-b` | the OS default | Where `peers.json` and the logs are kept, per network |
| `--workers` | 16 | Nodes probed at the same time |
| `--recheck` | `10m` | How often an answering node is probed again |
| `--testnet`, `--devnet`, `--simnet` | mainnet | The network to crawl |

`qdagseeder --help` lists every option.

## Check it

```bash
dig @203.0.113.5 n.seed.example.com A     # the seeder itself
dig n.seed.example.com A                  # through the delegation
```

Nodes ask for `n.` in front of the seed's name. The seed's own name gives the same kind of answer. The seeder
logs how many nodes it serves every minute.

## Troubleshooting

| What you see | Likely cause |
|---|---|
| `could not listen for DNS` | Another program uses the port, or the seeder may not bind port 53. See [Run](#run) |
| `no known nodes to crawl from` | First run without `--addpeer` |
| `the name server ... must not be inside the zone` | Give the server a name next to the seed's, such as `ns-seed.example.com` |
| `0 nodes known`, or 1 that is never served | The `--addpeer` node is down, unreachable or on another network. `--loglevel=debug` writes the reason to `qdagseeder.log` |
| Nodes known, but serving 0 | None of them has a public address with the default P2P port open |
| Works with `@203.0.113.5` but not without | The NS record is missing or has not spread yet, or port 53 is closed to the internet |

## Use it

Point one node at it:

```bash
qdag --dnsseed=seed.example.com
qdag --grpcseed=203.0.113.5:3737          # with --grpc-listen=:3737
```

To make every node use it, add the host name to `DNSSeeds` of the network in
[`domain/dagconfig/params.go`](../../domain/dagconfig/params.go) and release a new version. Run at least two
seeders, on servers of different operators, so that new nodes can still join when one is down.

## Limits against abuse

- One network (an IPv4 /24 or IPv6 /48) gets 20 full UDP answers per second. After that the seeder tells it to
  retry over TCP, which a forged source address cannot do. UDP answers are never larger than 512 bytes.
- An answer holds at most two nodes per IPv4 /16 or IPv6 /32 while there are others to give, so that one
  operator with many addresses cannot fill it.
- The list holds at most 50,000 addresses. Nodes that have not answered for three days are dropped.

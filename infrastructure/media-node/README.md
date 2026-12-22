# Another media server for Riwaq Meet

[العربية](README.ar.md)

Riwaq installs one media server (LiveKit) with Meet, and that is enough for most organizations. Add another when its
capacity is used up, when a branch should keep its media near, or so that meetings can move when one server stops.
A meeting is always on one server; servers are never joined into a cluster.

## What it needs

- A Linux machine (amd64 or arm64) with Docker Engine 24 or later and the Compose plugin.
- A name in DNS, such as `media-1.example.org`, that leads to it, and a fixed IPv4 address people can reach.
- A TLS certificate for that name: from Let's Encrypt, or your own. An authority of your own must be trusted by
  people's browsers, and added in Admin, Security, Authorities so that Meet trusts it.

| Port | Open to | What for |
|---|---|---|
| 443/tcp | people and the Riwaq server | joining a meeting, and Meet's control of the server |
| 7882/udp | people | sound and picture |
| 7881/tcp | people | sound and picture where UDP is blocked |
| 80/tcp | the internet | only while Let's Encrypt gives the certificate |

Port 7880 is LiveKit's own and stays on a private network.

## Set it up

```sh
cp node.env.example .env && chmod 600 .env   # then fill it in
docker compose up -d
docker compose ps                            # both services healthy or running
```

In Admin, open Meet, Servers, Add server:

- Address for people: `wss://media-1.example.org`
- Address for Meet: `https://media-1.example.org`
- API key and secret: the ones in `.env`

Press Test before you save. Meet then checks the server every few seconds and places new meetings on the server with
the most room. A server group with its networks (Admin, Meet, Servers, Balancing) keeps a branch on its own server.

## Capacity

There is no figure that holds for every meeting. Measure on your own machine: watch the server's page in Admin while
real meetings run, and set the highest number of people below the point where the processor passes about 70%.

## When it stops, and maintenance

When a server stops answering, Meet moves its meetings to another one. In our tests the picture was gone for about
13 to 16 seconds; it is not an uninterrupted switch. Before planned work, set the server to Drain (running meetings
stay until they end) or Maintenance (they move now, in one or two seconds) in Admin.

Recording runs only beside the media server that Riwaq installed. A meeting on another server moves there when
somebody starts to record it.

## Networks that let out nothing but HTTPS

Riwaq's own relay listens on port 3478. Some networks close it, and port 443 of the Riwaq server belongs to its web
server. The two cannot share it here. Run the relay of this directory on a second IP address:

```sh
docker compose --profile relay up -d
```

Fill in `RELAY_IP`, `RELAY_SECRET` and `NODE_BIND` in `.env`, put the certificate of the relay's name into
`certs/relay.pem` and `certs/relay.key`, and open 443/tcp and 3478 (udp and tcp) of that address. Then add it in
Admin, Meet, Media, Network with `turns:relay.example.org:443?transport=tcp` and the same secret, and press Test.

## Updating and removing it

Riwaq Agent does not manage this machine. Use the version of LiveKit named in this directory's `compose.yaml` for your
version of Riwaq: set the server to Drain in Admin, wait until it is empty, then `docker compose pull && docker compose up -d`.
To remove it, drain it, remove it in Admin, then `docker compose down`.

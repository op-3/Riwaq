#!/bin/sh
# Sets this participant's network. Run again to change it; every call replaces the previous setting.
#
#   net.sh <nat> <up> <down> <rtt> <jitter> <loss>
#     nat     cone       one public port per inside port, whoever it talks to (hole punching works)
#             symmetric  a new random public port per destination (carrier-grade NAT; only the relay works)
#             udpblock   cone, and every UDP packet dropped (a firewall that allows only TCP)
#             down       nothing passes (the network is gone)
#     up, down  rate, e.g. 10mbit, 800kbit, 0 for unlimited
#     rtt       added round trip, e.g. 100ms (half on each direction), 0 for none
#     jitter    e.g. 10ms, 0 for none
#     loss      on each direction, e.g. 2%, 0 for none
#   net.sh rebind   another public address and every translation forgotten (a phone moving from Wi-Fi to mobile)
#
# A participant with a public address of its own is not behind a router: it sits on the test internet directly.
# The environment names the router's two addresses: WAN_IP on the test internet, LAN_IP towards the participant.
set -eu
iface() { ip -o -4 addr show | awk -v ip="$1" '$4 ~ "^"ip"/" {print $2}' | cut -d@ -f1; }
WAN=$(iface "$WAN_IP")
LAN=$(iface "$LAN_IP")
[ -n "$WAN" ] && [ -n "$LAN" ] || { echo "interfaces not found" >&2; exit 1; }
INTERNET=${INTERNET:?the test internet, e.g. 198.51.100.0/24}

nat() { # mode source-address
  iptables -t nat -F POSTROUTING
  iptables -F FORWARD
  iptables -F INPUT
  case "$1" in
    cone | udpblock | down) iptables -t nat -A POSTROUTING -o "$WAN" -j SNAT --to-source "$2" ;;
    symmetric) iptables -t nat -A POSTROUTING -o "$WAN" -j SNAT --to-source "$2" --random-fully ;;
    *) echo "unknown nat $1" >&2; exit 2 ;;
  esac
  # Only the test internet, only through the WAN: never Docker's own gateway, which would skip the NAT and the shaping.
  ip route del default 2>/dev/null || true
  iptables -A FORWARD -i "$LAN" ! -o "$WAN" -j DROP
  iptables -A FORWARD -i "$LAN" ! -d "$INTERNET" -j DROP
  iptables -A FORWARD -i "$WAN" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  iptables -A FORWARD -i "$WAN" -j DROP
  # Packets nobody asked for are dropped silently, as home routers do. Answering a peer's early connectivity check
  # here would create a translation entry that turns this "cone" NAT into a symmetric one.
  iptables -A INPUT -i "$WAN" -m conntrack --ctstate NEW -j DROP
  [ "$1" = udpblock ] && iptables -I FORWARD 1 -i "$LAN" -p udp -j DROP
  [ "$1" = down ] && iptables -I FORWARD 1 -j DROP
  return 0
}

shape() { # device rate delay jitter loss
  tc qdisc del dev "$1" root 2>/dev/null || true
  sj=""; [ "$4" != 0 ] && sj="$4 distribution normal"
  sl=""; [ "$5" != 0 ] && sl="loss $5"
  sd="$3"; [ "$sd" = 0 ] && sd=0ms
  # netem alone reorders packets when it adds jitter, which real access links seldom do and which makes receivers
  # ask for retransmissions; with a rate set it keeps their order. 10gbit only orders: tbf below shapes.
  tc qdisc add dev "$1" root handle 1: netem delay "$sd" $sj $sl rate 10gbit limit 10000
  [ "$2" != 0 ] && tc qdisc add dev "$1" parent 1:1 handle 10: tbf rate "$2" burst 32kb latency 200ms
  return 0
}

half() { # 100ms -> 50ms
  v=${1%ms}
  [ "$v" = 0 ] && echo 0 || echo "$((v / 2))ms"
}

if [ "$1" = rebind ]; then
  MODE=$(cat /tmp/nat)
  CUR=$(cat /tmp/src)
  ALT=$(echo "$CUR" | awk -F. '{print $1"."$2"."$3"."($4 < 200 ? $4 + 50 : $4 - 50)}')
  ip addr add "$ALT/24" dev "$WAN" 2>/dev/null || true
  nat "$MODE" "$ALT"
  echo "$ALT" > /tmp/src
  conntrack -F >/dev/null 2>&1 || true
  echo "rebound $CUR -> $ALT"
  exit 0
fi

echo "$1" > /tmp/nat
echo "$WAN_IP" > /tmp/src
nat "$1" "$WAN_IP"
conntrack -F >/dev/null 2>&1 || true
D=$(half "$4")
J=$(half "$5")
shape "$WAN" "$2" "$D" "$J" "$6" # towards the internet: the participant's upload
shape "$LAN" "$3" "$D" "$J" "$6" # towards the participant: its download
echo "nat=$1 up=$2 down=$3 rtt=$4 jitter=$5 loss=$6"

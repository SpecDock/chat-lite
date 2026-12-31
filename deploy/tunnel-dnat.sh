#!/usr/bin/env bash
# Transparently route service traffic addressed to a peer's public IP through
# the WireGuard tunnel. Application configs can keep using public IPs while the
# packets actually travel over the tunnel. SSH (22) and the WireGuard UDP
# endpoint are never touched because only the listed TCP ports are rewritten.
#
# Usage (example for the 47 node, whose peer is 182):
#   PEER_PUBLIC_IP=182.61.144.18 PEER_WG_IP=10.253.74.2 PORTS=3000,9000,9001 \
#     bash deploy/tunnel-dnat.sh
#
# Rules are idempotent; install the script as a systemd oneshot service so they
# are restored on boot after wg-quick brings the tunnel up.
set -euo pipefail

PEER_PUBLIC_IP="${PEER_PUBLIC_IP:?peer public IP required}"
PEER_WG_IP="${PEER_WG_IP:?peer WireGuard IP required}"
PORTS="${PORTS:-3000,9000,9001}"
WG_IF="${WG_IF:-wg-chatlite}"

if [[ ! "$PEER_PUBLIC_IP" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]]; then
  echo "Invalid PEER_PUBLIC_IP: $PEER_PUBLIC_IP" >&2
  exit 2
fi
if [[ ! "$PEER_WG_IP" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]]; then
  echo "Invalid PEER_WG_IP: $PEER_WG_IP" >&2
  exit 2
fi
if [[ ! "$PORTS" =~ ^[0-9]+(,[0-9]+)*$ ]]; then
  echo "Invalid PORTS: $PORTS" >&2
  exit 2
fi

add_rule() {
  local table="$1"; shift
  if ! iptables -t "$table" -C "$@" 2>/dev/null; then
    iptables -t "$table" -I "$@" 2>/dev/null
  fi
}

# Host processes (OUTPUT) and container / forwarded traffic (PREROUTING).
add_rule nat PREROUTING -d "$PEER_PUBLIC_IP" -p tcp -m multiport --dports "$PORTS" -j DNAT --to-destination "$PEER_WG_IP"
add_rule nat OUTPUT -d "$PEER_PUBLIC_IP" -p tcp -m multiport --dports "$PORTS" -j DNAT --to-destination "$PEER_WG_IP"
# Containers on docker bridges need their source hidden behind the tunnel IP.
add_rule nat POSTROUTING -o "$WG_IF" -d "$PEER_WG_IP" -p tcp -m multiport --dports "$PORTS" -j MASQUERADE

echo "Tunnel DNAT active: $PEER_PUBLIC_IP:$PORTS -> $PEER_WG_IP (via $WG_IF)"

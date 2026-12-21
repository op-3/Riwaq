# A participant's home router: NAT, firewall and shaping between its LAN and the test "internet".
FROM alpine:3.25.1
RUN apk add --no-cache iptables iproute2 iproute2-tc conntrack-tools
COPY net.sh /net.sh
RUN chmod +x /net.sh
CMD ["sh", "-c", "sysctl -w net.ipv4.ip_forward=1 >/dev/null; /net.sh cone 0 0 0 0 0; exec sleep infinity"]

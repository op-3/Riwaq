# A disposable stand-in for a customer's server, used only by scripts/install-test.sh: Ubuntu 24.04 with systemd,
# and nothing of Docker. The installer has to install Docker itself, from Docker's repository, as on a real server.
FROM ubuntu:24.04@sha256:b70dd3c4c01054b2d52f59986b17a9b070612a0a8eee1bc8a8dde885bd120e18
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      systemd systemd-sysv dbus iproute2 ca-certificates curl gnupg >/dev/null \
 && rm -rf /var/lib/apt/lists/* \
 && systemctl mask getty.target systemd-logind.service console-getty.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

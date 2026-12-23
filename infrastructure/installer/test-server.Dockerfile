# A disposable stand-in for a customer's server, used only by scripts/install-test.sh: Ubuntu 24.04 with systemd,
# and nothing of Docker. The installer has to install Docker itself, from Docker's repository, as on a real server.
FROM ubuntu:24.04@sha256:b70dd3c4c01054b2d52f59986b17a9b070612a0a8eee1bc8a8dde885bd120e18
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      systemd systemd-sysv dbus iproute2 ca-certificates curl gnupg >/dev/null \
 && rm -rf /var/lib/apt/lists/* \
 && systemctl mask getty.target systemd-logind.service console-getty.service
# On a real server systemd shares the root mount at every start; in a container it doesn't, and the Agent's mount needs it.
RUN printf '[Unit]\nDefaultDependencies=no\nBefore=sysinit.target docker.service\n[Service]\nType=oneshot\nExecStart=/usr/bin/mount --make-rshared /\n[Install]\nWantedBy=sysinit.target\n' \
      > /etc/systemd/system/shared-root.service && systemctl enable -q shared-root.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

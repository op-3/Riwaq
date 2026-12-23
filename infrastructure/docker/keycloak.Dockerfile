# syntax=docker/dockerfile:1
# Riwaq's sign-in service: Keycloak with Riwaq's sign-in and email theme and its list of common passwords.
#   docker build -f infrastructure/docker/keycloak.Dockerfile -t riwaq-keycloak:dev .
# The address settings (KC_HOSTNAME, KC_HTTP_RELATIVE_PATH) differ by installation and are given at start, so
# the server is not started with --optimized: Keycloak applies a changed build option itself when it starts.

FROM node:26.13.0-alpine AS theme
WORKDIR /src
COPY scripts/build-keycloak-theme.mjs scripts/
COPY packages/assets packages/assets
COPY packages/design-tokens packages/design-tokens
COPY infrastructure/keycloak infrastructure/keycloak
RUN node scripts/build-keycloak-theme.mjs

FROM quay.io/keycloak/keycloak:26.8.4@sha256:d6fa62cdbf02f731d58ecc23d26dc90d3696a7bd839d6452189ad19b454bb165
COPY --from=theme --chown=keycloak:keycloak /src/infrastructure/keycloak/theme/riwaq /opt/keycloak/themes/riwaq
COPY --chown=keycloak:keycloak infrastructure/keycloak/password-blacklists/common.txt /opt/keycloak/data/password-blacklists/riwaq-common.txt
# What every installation has in common, built in so that a start only rebuilds for the address settings.
RUN /opt/keycloak/bin/kc.sh build --db=postgres --health-enabled=true
ENTRYPOINT ["/opt/keycloak/bin/kc.sh"]
CMD ["start"]

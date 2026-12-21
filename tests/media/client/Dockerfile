# A participant's computer: Chromium and Firefox from Playwright's image, with fake camera and microphone.
FROM mcr.microsoft.com/playwright:v1.66.0-noble
RUN apt-get update && apt-get install -y --no-install-recommends iproute2 && rm -rf /var/lib/apt/lists/*
WORKDIR /agent
RUN npm init -y >/dev/null && npm install --no-audit --no-fund playwright-core@1.66.0 >/dev/null
COPY agent.mjs .
CMD ["sleep", "infinity"]

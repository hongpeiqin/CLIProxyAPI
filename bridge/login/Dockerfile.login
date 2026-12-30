FROM node:22-bookworm-slim
ARG PLAYWRIGHT_VERSION=1.62.1
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
    chromium xvfb x11-utils x11vnc openbox websockify fonts-noto-cjk ca-certificates python3 \
    && rm -rf /var/lib/apt/lists/* \
    && ln -sf /usr/local/bin/node /usr/bin/node \
    && npm install --prefix /opt/muse --no-audit --no-fund --ignore-scripts "playwright-core@$PLAYWRIGHT_VERSION" \
    && ln -s /opt/muse/node_modules/playwright-core /opt/muse/playwright-core \
    && useradd -u 501 -g 20 -d /home/browser -m browser
USER 501:20
WORKDIR /tmp
HEALTHCHECK NONE
ENTRYPOINT ["/usr/bin/node"]
CMD ["--version"]

# syntax=docker/dockerfile:1

# --- Stage 1: build the client and server bundles ---
FROM node:26-slim AS build

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .
RUN npm run build

# --- Stage 2: runtime image ---
# webpack.server.config.js bundles every dependency into build/server.js, so the runtime image
# needs only that output, not node_modules.
FROM node:26-slim

WORKDIR /app
ENV NODE_ENV=production
RUN chown node:node /app

COPY --from=build --chown=node:node /app/build ./build

USER node
CMD ["node", "build/server.js"]

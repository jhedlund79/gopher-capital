# syntax=docker/dockerfile:1
FROM node:26-alpine AS build
WORKDIR /app
# Corepack is no longer bundled with Node 25+, so install the pinned pnpm directly.
RUN npm install -g pnpm@12.30.1
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80

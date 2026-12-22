# The console as an nginx image. WARD_ISSUER is ward's issuer, where
# operators sign in. BELL_CONSOLE_APP is the ID of the app they sign in to, as
# in bell's console.app. BELL_SERVER names where bell's API is: an address, or
# / for the console's own origin. Build from this directory:
#
#	docker build -t bell-console .
#	docker run -p 8083:80 -e WARD_ISSUER=https://auth.example.com \
#	  -e BELL_CONSOLE_APP=<app ID> -e BELL_SERVER=https://bell.example.com bell-console
FROM node:24-alpine AS build
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY patches ./patches
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM nginx:1.29-alpine
COPY deploy/nginx.conf.template /etc/nginx/templates/default.conf.template
COPY deploy/config.envsh /docker-entrypoint.d/10-bell-config.envsh
COPY --from=build /src/dist /usr/share/nginx/html

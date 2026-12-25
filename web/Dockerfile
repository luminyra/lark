# The console as an nginx image. WARD_ISSUER is ward's issuer, where
# operators sign in, LARK_CONSOLE_APP the ID of the console's app there,
# which is console.app in lark's configuration, and LARK_SERVER where lark's
# HTTP API is: an address, or / for the console's own origin behind one
# reverse proxy. LARK_FILES, optional, names the origins that attachments are
# downloaded from, for the pictures of reported messages. Build from this
# directory:
#
#	docker build -t lark-console .
#	docker run -p 8080:80 -e WARD_ISSUER=https://auth.example.com \
#	  -e LARK_CONSOLE_APP=... -e LARK_SERVER=https://lark.example.com \
#	  -e LARK_FILES=https://chat-files.s3.example.com lark-console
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
COPY deploy/config.envsh /docker-entrypoint.d/10-lark-config.envsh
COPY --from=build /src/dist /usr/share/nginx/html

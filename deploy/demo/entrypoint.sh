#!/bin/sh
# Demo entrypoint: wait for PostgreSQL by retrying the migrations, prepare the keys, serve.
set -eu

tries=0
until collector migrate; do
  tries=$((tries + 1))
  if [ "$tries" -ge 30 ]; then
    echo "ERROR: migrations failed 30 times, giving up" >&2
    exit 1
  fi
  sleep 2
done
collector-admin keys init
exec collector serve

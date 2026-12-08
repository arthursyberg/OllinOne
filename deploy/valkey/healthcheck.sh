#!/bin/sh
# Valkey is healthy once the Hub's user can sign in over the Unix socket.
set -eu
pw=$(cat /run/valkey-admin/hub-password)
valkey-cli -s /run/valkey-admin/valkey.sock --no-auth-warning --user hub --pass "$pw" ping | grep -q PONG

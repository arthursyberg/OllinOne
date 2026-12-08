#!/bin/sh
# Starts Valkey, the server behind every App's Redis databases.
#
# Valkey joins every App network that needs Redis, so no one may use it
# without a password: the default user is turned off, and the Hub signs in
# as "hub" over a Unix socket in the valkey-admin volume, which only the
# Hub and Valkey mount. The hub user's password is made here on first
# start and kept in that volume for the Hub to read.
#
# App users live in the ACL file. The Hub adds and removes them and saves
# the file after each change, so they survive a Valkey restart. Each one
# may use only its own database (Valkey 9's db= selector).
#
# Apps share the memory limit, OLLINONE_VALKEY_MAXMEMORY: past it, writes
# fail rather than evicting another App's keys.
set -eu

admin=/run/valkey-admin
acl=/data/users.acl

umask 077
if [ ! -s "$admin/hub-password" ]; then
	head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$admin/hub-password.new"
	mv "$admin/hub-password.new" "$admin/hub-password"
fi
# The Hub runs as another user; only it and Valkey mount this volume.
chmod 0644 "$admin/hub-password"
chown valkey:valkey "$admin"
chmod 0755 "$admin"

# Keep the App users the Hub saved, and set the default and hub users
# afresh, so a changed password file or a hand-edited ACL file cannot lock
# the Hub out or let anyone in without a password.
touch "$acl"
grep -v -E '^user (default|hub) ' "$acl" >"$acl.new" || true
printf 'user default off resetkeys resetchannels -@all\n' >>"$acl.new"
printf 'user hub on >%s ~* &* +@all\n' "$(cat "$admin/hub-password")" >>"$acl.new"
mv "$acl.new" "$acl"
chown -R valkey:valkey /data

exec docker-entrypoint.sh valkey-server \
	--aclfile "$acl" \
	--databases 1024 \
	--appendonly yes \
	--maxmemory "${OLLINONE_VALKEY_MAXMEMORY:-512mb}" \
	--maxmemory-policy noeviction \
	--unixsocket "$admin/valkey.sock" \
	--unixsocketperm 777

#!/bin/sh
set -eu

if [ "$(id -u)" -eq 0 ]; then
	# 老版本以 root 写入数据卷。只做一次递归迁移，避免每次启动都遍历大量日志文件。
	chown 10001:10001 /data
	chmod 0700 /data
	marker=/data/.onessh-uid-10001
	if [ ! -e "$marker" ]; then
		chown -R 10001:10001 /data
		chmod 0700 /data
		: > "$marker"
		chown 10001:10001 "$marker"
		chmod 0600 "$marker"
	fi
	exec su-exec 10001:10001 "$@"
fi

exec "$@"

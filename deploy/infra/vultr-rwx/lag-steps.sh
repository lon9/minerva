#!/usr/bin/env bash
# window.sh phase bare: "writer <volume-dir>" pushes a new commit to refs/heads/lag every second;
# "reader <volume-dir>" prints when each new value of that ref becomes visible.
set -uo pipefail
git config --global user.email check@example.com
git config --global user.name check
git config --global --add safe.directory '*'
V=$2
if [ "$1" = writer ]; then
	git clone -q --shared "$V/minerva.git" /tmp/w && cd /tmp/w || exit 1
	for i in $(seq 1 15); do
		echo "$i" >>lag.txt
		git add lag.txt
		git commit -qm "lag $i"
		git push -q -f "$V/minerva.git" HEAD:refs/heads/lag
		echo "W $(git rev-parse HEAD) $(date +%s%N)"
		sleep 1
	done
else
	last=
	end=$(($(date +%s) + 90))
	while [ "$(date +%s)" -lt "$end" ]; do
		c=$(git --git-dir="$V/minerva.git" rev-parse -q --verify refs/heads/lag 2>/dev/null || true)
		if [ -n "$c" ] && [ "$c" != "$last" ]; then
			echo "R $c $(date +%s%N)"
			last=$c
		fi
		sleep 0.02
	done
fi

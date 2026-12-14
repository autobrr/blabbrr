#!/usr/bin/env bash
set -u
here=$(cd "$(dirname "$0")" && pwd)
case ${PROBE_SHARD:-0} in
    2|4)
        nohup caffeinate -dimsu -t 3600 >/dev/null 2>&1 &
        disown
        echo "PROBE-REMEDY shard=${PROBE_SHARD:-0} caffeinate started"
        ;;
    *)
        echo "PROBE-REMEDY shard=${PROBE_SHARD:-0} control"
        ;;
esac
bash "$here/probe-state.sh" job-start full

#!/usr/bin/env bash
set -u
here=$(cd "$(dirname "$0")" && pwd)
case ${PROBE_SHARD:-0} in
    1|2|3|4)
        nohup bash -c 'while true; do caffeinate -u -t 1; sleep 60; done' >/dev/null 2>&1 &
        echo "PROBE-REMEDY shard=${PROBE_SHARD:-0} activity loop started"
        ;;
    *)
        echo "PROBE-REMEDY shard=${PROBE_SHARD:-0} control"
        ;;
esac
bash "$here/probe-state.sh" job-start

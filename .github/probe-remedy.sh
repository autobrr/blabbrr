#!/usr/bin/env bash
set -u
case ${PROBE_SHARD:-0} in
    1|2)
        sudo mdutil -a -i off
        ;;
    3)
        sudo mdutil -a -i off
        sudo launchctl bootout system/com.apple.metadata.mds 2>&1 | head -3
        sudo killall mds mds_stores mdworker_shared 2>&1 | head -3
        ;;
esac
echo "PROBE-REMEDY shard=${PROBE_SHARD:-0} $(mdutil -a -s 2>&1 | tr '\n' ' ')"

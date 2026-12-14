#!/usr/bin/env bash
set -u

label=${1:-state}

if [[ $(uname) != Darwin ]]; then
    echo "PROBE-STATE $label up=$(cut -d. -f1 /proc/uptime) load=$(cut -d' ' -f1 /proc/loadavg)"
    exit 0
fi

boot=$(sysctl -n kern.boottime | sed -E 's/^\{ sec = ([0-9]+).*/\1/')
now=$(date +%s)
idle=$(ioreg -c IOHIDSystem 2>/dev/null | awk '/HIDIdleTime/ { print int($NF / 1000000000); exit }')
lock=$(ioreg -n Root -d1 2>/dev/null | grep -o 'CGSSessionScreenIsLocked"=[A-Za-z]*' | head -1)
saver=$(pgrep -lf 'ScreenSaverEngine|legacyScreenSaver' 2>/dev/null | cut -c1-50 | tr '\n' ';')
display=$(pmset -g log 2>/dev/null | grep -aE 'Display is turned|Wake |Sleep |DarkWake' | tail -2 | cut -c1-70 | tr '\n' ';')
wrangler=$(pmset -g powerstate IODisplayWrangler 2>/dev/null | tail -1 | tr -s ' \t' ' ')
asleep=$(system_profiler SPDisplaysDataType 2>/dev/null | grep -iE 'Asleep|Online|Resolution' | tr -s ' ' | tr '\n' ';')
holds=$(pmset -g assertions 2>/dev/null | grep -E '^ +(PreventUserIdleDisplaySleep|PreventUserIdleSystemSleep|UserIsActive|NetworkClientActive|BackgroundTask)' | tr -s ' ' | tr '\n' ';')
memory=$(memory_pressure -Q 2>/dev/null | tail -1 | grep -o '[0-9]*%')
swap=$(sysctl -n vm.swapusage 2>/dev/null | sed -E 's/.*used = ([0-9.]+M).*/\1/')
gpu=$(ioreg -r -d 1 -w 0 -c IOAccelerator 2>/dev/null | grep -o '"Device Utilization %"=[0-9]*' | head -1)
load=$(sysctl -n vm.loadavg | tr -d '{}' | awk '{print $1}')
keeper=$(pgrep -f 'do caffeinate' 2>/dev/null | wc -l | tr -d ' ')

echo "PROBE-STATE $label up=$((now - boot)) idle=${idle:-?} keeper=$keeper load=$load lock=${lock:-none} saver=${saver:-none} wrangler=[${wrangler:-none}] sp=[${asleep:-none}] holds=[$holds] mem=${memory:-?} swap=${swap:-?} gpu=${gpu:-?} log=[${display:-none}]"

if [[ ${2:-} == full ]]; then
    pmset -g 2>&1 | tr -s ' ' | sed 's/^/PROBE-PMSET /'
    pmset -g assertions 2>&1 | grep -E 'pid [0-9]+' | cut -c1-160 | sed 's/^/PROBE-ASSERT /'
    defaults -currentHost read com.apple.screensaver 2>&1 | tr -s ' \n' ' ' | sed 's/^/PROBE-SAVER host /'
    echo
    defaults read com.apple.screensaver 2>&1 | tr -s ' \n' ' ' | sed 's/^/PROBE-SAVER user /'
    echo
    sysadminctl -screenLock status 2>&1 | sed 's/^/PROBE-LOCK /'
    system_profiler SPDisplaysDataType 2>&1 | tr -s ' ' | sed 's/^/PROBE-DISPLAY /'
fi

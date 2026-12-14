# shellcheck shell=bash disable=SC2317
# Functions (launch, shot, quit, x) come from scripts/gui-smoke.sh.
# README screenshots (run with scripts/gui-smoke.sh <dir> scripts/gui-steps/readme.sh).
# Coordinates assume the default 1200×780 window on a 1280×800 screen; cshot crops
# the screenshot to the window.
cshot() { shot "$1" "${2:-1.5}"; convert "/out/$1.png" -crop 1200x780+40+10 +repage "/out/$1.png"; }

launch light en
sleep 6                       # the first start of WebKit can be slow
x mousemove 120 127 click 1   # Local
sleep 2
x mousemove 400 249 click 1   # emails
sleep 1.5
x mousemove 640 253 click 1   # the Laravel job
cshot jobs-light-en 2
x key Escape
sleep 0.4
x mousemove 400 317 click 1   # orders
sleep 1.5
x mousemove 457 89 click 1    # console
sleep 1.5
x mousemove 600 765 click 1
x type --delay 20 'watch orders'
x key Return
sleep 0.8
x type --delay 20 'reserve-with-timeout 2'
x key Return
sleep 1.5
cshot console-en 1
quit

launch dark zh-CN
x mousemove 120 127 click 1
sleep 2
x mousemove 400 317 click 1   # orders
sleep 1.5
x mousemove 640 253 click 1
cshot jobs-dark-zh-CN 2
quit

launch light en
x mousemove 120 172 click 1   # jump host: fingerprint prompt
cshot hostkey-en 3
x key Return
sleep 3
x mousemove 140 172 sleep 0.5 mousemove 262 172 sleep 0.3 click 1   # edit it
cshot conn-editor-en 2
quit

launch light zh-CN
x mousemove 140 172 sleep 0.5 mousemove 262 172 sleep 0.3 click 1
cshot conn-editor-zh-CN 2
quit

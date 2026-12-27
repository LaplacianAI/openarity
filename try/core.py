#!/usr/bin/env python3
"""Stands in for the program beneath the window: shows what lies in $BUBBLE/state.json each time that changes, and notes what it is told."""
import os, sys, time, threading, json
d = os.environ['BUBBLE']
open(d + '/starts', 'a').write('x')
def hears():
    for line in sys.stdin:
        with open(d + '/did.txt', 'a') as f: f.write(line)
    os._exit(0)
threading.Thread(target=hears, daemon=True).start()
was = None
while True:
    try: now = json.dumps(json.load(open(d + '/state.json')))
    except Exception: now = was
    if now != was and now:
        print(now, flush=True); was = now
    time.sleep(0.02)

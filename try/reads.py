"""It reads out an answer, and they talk over it. The loudspeaker is heard in the microphone, as in a room; whoever talks is heard there alone."""
import json, os, re, subprocess as sp, sys, threading, time
core, team = sys.argv[1:3]; at = '127.0.0.1:21999'; bad = []
def check(what, ok): print(('ok  ' if ok else 'BAD ') + what, flush=True); ok or bad.append(what)
said = []; t = sp.Popen([team, at], stdout=sp.PIPE, text=True)
def hears():
    for l in t.stdout:
        if l.startswith('SAID'): _, when, text = l.strip().split(' ', 2); said.append((float(when), text)); print(f'        team hears: {text}', flush=True)
threading.Thread(target=hears, daemon=True).start(); time.sleep(2)
loud = []; m = sp.Popen(['/tmp/meter', 'BlackHole 16ch'], stdout=sp.PIPE, text=True)
def meters():
    for l in m.stdout: a, b = l.split(); loud.append((float(a), float(b)))
threading.Thread(target=meters, daemon=True).start()
p = sp.Popen([core, 'run'], stdin=sp.PIPE, stdout=sp.PIPE, text=True); now = {}; talks = []
def shows():
    for l in p.stdout:
        now.clear(); now.update(json.loads(l)); v = now.get('voice') or {}
        if not talks or talks[-1][1:] != (v.get('talks', False), v.get('words', '')): talks.append((time.time(), v.get('talks', False), v.get('words', '')))
threading.Thread(target=shows, daemon=True).start()
def does(**d): p.stdin.write(json.dumps(d) + '\n'); p.stdin.flush()
def until(what, is_, most=60):
    began = time.time()
    while time.time() - began < most:
        try:
            if is_(): check(f'{what} ({time.time()-began:.1f} s)', True); return True
        except (KeyError, TypeError, AttributeError, IndexError): pass
        time.sleep(.02)
    check(f'{what}: never. It shows {json.dumps({k: now.get(k) for k in ("voice", "talk")})[:700]}', False); return False
voice = lambda: now.get('voice') or {}
until('it is linked', lambda: now['linked']['person'] == 'Dana')
until('its ear is there', lambda: 'voice' in now and not voice().get('comes'), 600); time.sleep(30)
print('reads', now['models'].get('reads'), json.dumps(now['models'].get('says'))[:300])
does(do='hear', yes=True); until('it hears them', lambda: voice()['on'], 30); time.sleep(1.5)
plain = lambda s: re.sub(r'[^a-z0-9 ]', '', s.lower()).strip()
def person(line): # by the microphone alone
    return sp.Popen(['say', '-v', 'Daniel', '-a', 'BlackHole 2ch', line])
def sounds(since, most=.004): return [x for x in loud if x[0] > since and x[1] > most]
def spans(since): # when it was heard, with gaps of up to 0.6 s
    out = []
    for a, b in sounds(since):
        if out and a - out[-1][1] < .6: out[-1][1] = a; out[-1][2].append(b)
        else: out.append([a, a, [b]])
    return [(round(x - since, 2), round(y - since, 2), round(sum(l) / len(l), 4)) for x, y, l in out]
def asks(line='what is new'):
    n = len(said); person(line).wait(); ended = time.time(); until(f'the team hears “{line}”', lambda: len(said) > n and plain(said[n][1]).startswith(plain(line)[:6]), 20); return ended
for i in range(2):
    ended = asks(); n = len(said); until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15); first = sounds(ended)[0][0] - ended
    time.sleep(16); print(f'   round {i}: the first word {first:.2f} s after theirs; heard {spans(ended)}')
    print('   it saw:', [(round(a - ended, 2), b, c) for a, b, c in talks if a > ended][:12])
    check('it did not answer itself: ' + str(said[n:]), len(said) == n); check('all of it was read out', len(sounds(ended)) * .05 > 7)
ended = asks(); n = len(said); until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15); time.sleep(2.5); began = time.time(); person('reply to Priya that Friday works').wait(); over = time.time()
until('they are heard over it', lambda: len(said) > n and 'priya' in said[-1][1].lower(), 20); time.sleep(3)
print('   they began at', round(began - ended, 2), 'and ended at', round(over - ended, 2), '; it was heard', spans(ended)); print('   it saw:', [(round(a - ended, 2), b, c) for a, b, c in talks if a > ended][:16])
print('   the team heard', said[n:]); check('and what the team is told is theirs alone', all('friday' in plain(x[1]) and 'noon' not in plain(x[1]) and 'room' not in plain(x[1]) for x in said[n:]))
quiet = [x for x in loud if x[0] > began and x[1] > .004]; print('   loudness as they talk:', [(round(a - began, 2), b) for a, b in quiet][:60:2])
ended = asks(); n = len(said); until('it reads the answer out', lambda: len(sounds(ended)) > 3, 15); time.sleep(2); began = time.time(); person('stop').wait(); time.sleep(4)
print('   after stop it was heard', spans(ended), 'they said it at', round(began - ended, 2)); check('a stop ends it', not sounds(time.time() - 2))
does(do='hear', yes=False); p.stdin.close(); p.wait(20); t.kill(); m.kill(); print('BAD:', bad) if bad else print('all of it works'); sys.exit(1 if bad else 0)

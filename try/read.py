"""read.py <trial log> <meter log>: what was loud in each part of the trial."""
import sys
marks=[(float(l.split(' | ')[0]),l.split(' | ',1)[1].rstrip()) for l in open(sys.argv[1]) if ' | ' in l]
louds=[(n,[tuple(map(float,l.split())) for l in open(f) if len(l.split())==4]) for n,f in zip(('beside','inside'),sys.argv[2:])]
tops=[(t,w) for t,w in marks if not w.startswith(' ')]
for i,(t,w) in enumerate(tops):
    end=tops[i+1][0] if i+1<len(tops) else t+1
    print(w)
    for u,x in marks:
        if x.startswith(' ') and t<=u<end: print(f'    +{(u-t)*1000:5.0f} ms {x.strip()[:230]}')
    for name,k,loud in [(f'{n} {w}',k,l) for w,k in (('music',1),('by unit',2),('by queue',3)) for n,l in louds]:
        out=[]; at=t
        while at<end-.02:
            some=[m[k] for m in loud if at<=m[0]<at+.1]
            out.append(f'{max(some)*100:.0f}' if some else '-'); at+=.1
        if any(x not in('0','-') for x in out) or k==1: print(f'    {name:16}',' '.join(out))

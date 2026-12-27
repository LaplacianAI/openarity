# The dialog as it was before the review, on a view that is not there: does the test notice?
p='Sources/Window/Settings.swift'; s=open(p).read()
i=s.index('						.confirmationDialog('); j=s.index('				}\n',i); d=s[i:j]; s=s[:i]+s[j:]
a='			ForEach(now.talk.filter { $0.do == "forget" }) { e in\n'; assert s.count(a)==1
s=s.replace(a,'			EmptyView()'+d.strip()+'\n'+a); open(p,'w').write(s); print('as it was')

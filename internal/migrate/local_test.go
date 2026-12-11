package migrate

import (
 "os"
 "path/filepath"
 "testing"

 "guixu/internal/ledger"
 "guixu/internal/spec"
)

func TestLocalPreviewAndConfirm(t *testing.T) {
 base:=t.TempDir()
 source:=filepath.Join(base,"import")
 root:=filepath.Join(base,"owned")
 if err:=os.Mkdir(source,0700);err!=nil {t.Fatal(err)}
 s,ok:=spec.Get("airsnip")
 if !ok {t.Fatal("missing spec")}
 exe:=filepath.Join(source,s.Layout.Anchor)
 if err:=os.WriteFile(exe,[]byte("version"),0600);err!=nil {t.Fatal(err)}
 for _, bad := range []struct{root,version string}{{source,"1.0"},{filepath.Join(source,"nested"),"1.0"},{root,"../1"}}{
  if _,_,err:=PreviewLocal(bad.root,source,bad.version,s);err==nil {t.Fatalf("unsafe preview: %+v",bad)}
 }
 p,apply,err:=PreviewLocal(root,source,"v1.0",s)
 if err!=nil {t.Fatal(err)}
 if _,err:=os.Stat(root);!os.IsNotExist(err) {t.Fatalf("preview wrote root: %v",err)}
 if err:=os.WriteFile(exe,[]byte("changed size"),0600);err!=nil {t.Fatal(err)}
 if err:=apply();err==nil {t.Fatal("accepted changed inventory")}
 if _,err:=os.Stat(p.To);!os.IsNotExist(err) {t.Fatalf("failed confirmation placed files: %v",err)}
 p,apply,err=PreviewLocal(root,source,"v1.0",s)
 if err!=nil {t.Fatal(err)}
 if err:=apply();err!=nil {t.Fatal(err)}
 data,err:=os.ReadFile(filepath.Join(p.To,s.Layout.Anchor))
 if err!=nil || string(data)!="changed size" {t.Fatalf("placement: %q, %v",data,err)}
 book,err:=ledger.ReadOwnLedger(root)
 if err!=nil {t.Fatal(err)}
 entry:=book.Entries[s.ID]
 if len(entry.Versions)!=1 || entry.Versions[0]!="1.0" || entry.ActiveVersion!="" {t.Fatalf("wrong import record: %+v",entry)}
}

package migrate

import (
 "fmt"
 "os"
 "path/filepath"
 "strings"

 "guixu/internal/engine"
 "guixu/internal/ledger"
 "guixu/internal/spec"
)

// PreviewLocal binds confirmation to this exact source, destination and inventory.
func PreviewLocal(root, source, version string, s spec.Spec) (Plan, func() error, error) {
 v, err := engine.ParseVersion(version)
 if err != nil { return Plan{}, nil, err }
 if strings.TrimRight(v.Normalized, ". ") != v.Normalized || !filepath.IsLocal(v.Normalized) || strings.ContainsAny(v.Normalized, `/\:*?"<>|`) {
  return Plan{}, nil, fmt.Errorf("版本不能用作目录名：%q", version)
 }
 if !filepath.IsAbs(source) { return Plan{}, nil, fmt.Errorf("请选择版本所在的绝对目录") }
 source, err = filepath.EvalSymlinks(source)
 if err != nil { return Plan{}, nil, err }
 // Resolve the existing prefix even on first use, before the data root exists.
 resolved := root
 for {
  _, err = os.Lstat(resolved)
  if !os.IsNotExist(err) { break }
  next := filepath.Dir(resolved)
  if next == resolved { break }
  resolved = next
 }
 suffix, err := filepath.Rel(resolved, root)
 if err != nil { return Plan{}, nil, err }
 resolved, err = filepath.EvalSymlinks(resolved)
 if err != nil { return Plan{}, nil, err }
 resolved = filepath.Join(resolved, suffix)
 for _, pair := range [][2]string{{source,resolved},{resolved,source}} {
  rel, e := filepath.Rel(pair[0],pair[1])
  if e == nil && (rel == "." || filepath.IsLocal(rel)) { return Plan{},nil,fmt.Errorf("源目录与归墟数据目录不能重叠") }
 }
 mover := Mover{OwnRoot:root,From:source}
 p, err := mover.PlanFor(s,v.Normalized)
 if err != nil { return Plan{},nil,err }
 return *p, func() error {
  return ledger.WithOwnWrite(root,func(book *ledger.OwnLedger) error {
   return mover.place(s,p,book)
  })
 }, nil
}

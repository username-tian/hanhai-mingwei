package dao
import("testing";"hanhai-mingwei/internal/entity")
func TestQASameSettings(t *testing.T){
 a,b:=`{"wiki":{"template_id":"w"}}`,`{"wiki":{"template_id":"w","disabled":false}}`
 x,e:=entity.ParseCompileDefaultsPayload(a);if e!=nil{t.Fatal(e)}
 y,e:=entity.ParseCompileDefaultsPayload(b);if e!=nil{t.Fatal(e)}
 if x["wiki"]!=y["wiki"]{t.Fatal("unexpected different slots")}
 if !compileDefaultsEquivalent(a,b){t.Fatal("equivalent slots treated as changed: omitted disabled vs false")}
}

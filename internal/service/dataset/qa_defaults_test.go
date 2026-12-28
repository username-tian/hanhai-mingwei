package dataset
import("testing";"time";"hanhai-mingwei/internal/entity";"hanhai-mingwei/internal/ingestion/task";"hanhai-mingwei/internal/dao";"github.com/glebarez/sqlite";"gorm.io/gorm")
func TestQAOnlyGraphChanged(t *testing.T){
 db,e:=gorm.Open(sqlite.Open(":memory:"),&gorm.Config{});if e!=nil{t.Fatal(e)}
 if e:=db.AutoMigrate(&entity.TenantKnowledgeCompileDefault{});e!=nil{t.Fatal(e)}
 d:=dao.NewTenantKnowledgeCompileDefaultDAO()
 v1,_,e:=d.Save(t.Context(),db,"qa",`{"wiki":{"template_id":"w"},"graph":{"template_id":"g1"}}`);if e!=nil{t.Fatal(e)}
 v2,_,e:=d.Save(t.Context(),db,"qa",`{"wiki":{"template_id":"w"},"graph":{"template_id":"g2"}}`);if e!=nil{t.Fatal(e)}
 plan:=&task.CompilationPlan{PlanRevision:v2,Kinds:[]task.PlannedKind{{Kind:"wiki",TemplateID:"w"},{Kind:"graph",TemplateID:"g2"}}}
 now:=time.Now()
 wiki:=entity.KnowledgeCompileJob{DocumentID:"a",SourceRevision:"same",ResultRevision:"same",Kind:"wiki",TemplateID:"w",PlanRevision:v1,State:entity.CompileJobDone,MergedAt:&now,ResultCount:1}
 for _,i:=range currentCompilationItems(plan,map[string]string{"a":"same"},[]entity.KnowledgeCompileJob{wiki},true){
 if i.Kind=="wiki" && (i.DocsDone!=1||i.CanBackfill){t.Fatalf("after graph-only change %d->%d: wiki=%s, done=%d, backfill=%t",v1,v2,i.State,i.DocsDone,i.CanBackfill)}
 }
}

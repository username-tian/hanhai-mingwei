package docgen
import("testing";"time";"hanhai-mingwei/internal/docgen/clientsvc";"hanhai-mingwei/internal/docgen/clientsvc/clientsvctest")
func TestQAWordShort(t *testing.T){
 service:=clientsvctest.Start(t)
 service.OfKind(clientsvc.KindDocument)
 writer:=&scripted{answers:[]string{`{"changes":"将第二段预算调整为120万元","title":"改动了标题","edits":[{"index":2,"blocks":[{"type":"p","text":"预算120万元"}]},{"index":3,"blocks":[{"type":"p","text":"负责人陈宁"}]}]}`}}
 g:=generator(writer,nil,nil)
 g.Budget=time.Nanosecond
 first:=report()
 first.Content.Document.Blocks=[]Block{{Type:"p",Text:"项目青屿"},{Type:"p",Text:"预算100万元"},{Type:"p",Text:"负责人林青"}}
 second,err:=g.Revise(teamContext(t),first,Request{Text:"生成可编辑的 Word"},"只把第二段预算从100万元改为120万元，其他内容和标题不变")
 if err!=nil{t.Fatalf("inspect revision refusal: %v",err)}
 if second.Question!=nil{t.Log("asked for clarification");return}
 d:=second.Content.Document
 if d.Title!="试点总结"||d.Blocks[2].Text!="负责人林青" {t.Errorf("accepted non-target edits: title=%s third=%s",d.Title,d.Blocks[2].Text)}
}

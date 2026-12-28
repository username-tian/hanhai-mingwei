package sharing
import("testing";"hanhai-mingwei/internal/entity")
func TestQAUseOnlyMember(t *testing.T){
 f:=newFixture(t)
 owner:=as(t.Context(),"creator-1")
 _,err:=f.service.SetGrant(owner,"dataset","kb",entity.GranteeTypeUser,"member-1",entity.GrantPermissionUse)
 if err!=nil{t.Fatal(err)}
 review,err:=f.service.Review(owner,"dataset","kb")
 if err!=nil{t.Fatal(err)}
 for _,g:=range review.Grants{if g.GranteeID=="member-1"{
   if g.CanTransfer{t.Errorf("use-only active member wrongly shown as transferable")}
   if err:=f.service.TransferDataset(owner,"dataset","kb","member-1");err==nil{t.Error("unexpected transfer")}else{t.Log("transfer correctly declined at write")}
   return
 }}
 t.Fatal("fixture: missing grant")
}
func TestQAMaskedDisplayName(t *testing.T){
 f:=newFixture(t)
 const address="synthetic@example.test"
 if err:=f.db.Model(&entity.User{}).Where("id = ?","member-1").Updates(map[string]any{"nickname":"","email":address}).Error;err!=nil{t.Fatal(err)}
 list,e:=f.service.EligibleEditors(as(t.Context(),"creator-1"),"dataset","kb","",0)
 if e!=nil{t.Fatal(e)}
 for _,item:=range list{ if item.UserID=="member-1"{if item.DisplayName==address{t.Error("unmasked synthetic email in display_name")};return}}
 t.Fatal("fixture: candidate missing")
}

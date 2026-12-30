package saya

import (
 "encoding/json"
 "net/http/httptest"
 "testing"
 "strings"
)

func TestWorkspaceOwnerBoundaries(t *testing.T){
 e:=newEngine(t,rx7900xtx)
 server:=httptest.NewServer(e.ForUser(func(){})); defer server.Close()
 e.Address=server.URL
 c,k:=windowToken(t,e,server.URL)
 post:=func(path,body string,want int)string{
  t.Helper()
  status,out:=ask(t,"POST",server.URL+"/api/"+path,body,"Cookie",c,"X-Saya",k,"Content-Type","application/json")
  if status!=want{t.Fatalf("%s %d: %s",path,status,out)}
  return out
 }
 manifest:="{\"schema\":1,\"id\":\"art-worker\",\"name\":\"Art\",\"offers\":[\"art.test\"]}"
 if code,_:=ask(t,"POST",server.URL+"/api/workshop/register",manifest);code<400{t.Fatal("unprotected registration")}
 post("workshop/register",strings.Replace(manifest,"{","{\"command\":\"ignore\",",1),400)
 post("workshop/register",manifest,200)
 post("workshop/export",manifest,200)
 m,ok:=e.module("art-worker")
 if !ok || m.Command!="" || m.KeyHash!="" {t.Fatal("unexpected authority")}
 var p gameProject
 if err:=json.Unmarshal([]byte(post("projects",`{"title":"Demo","brief":{},"decisions":["Keep"],"interview":{"answers":{"0.0":"private"}}}`,200)),&p);err!=nil{t.Fatal(err)}
 b,_:=json.Marshal(p)
 post("projects",string(b),200)
 post("projects",string(b),409)
 if strings.Contains(post("report?save=1","{}",200),"private"){t.Fatal("project leaked")}
}

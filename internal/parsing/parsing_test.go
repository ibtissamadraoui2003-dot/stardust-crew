package parsing

import (
	"testing"

	"stardust/internal/models"
)

func TestDecodeValid(t *testing.T) {
	typ, req, err := Decode([]byte(`{"type":"hello","data":{"name":" Ibtissam ","password":"secret","client":"WEB"}}`))
	if err != nil || typ != models.MsgHello {
		t.Fatalf("hello : %v %v", typ, err)
	}
	h := req.(*models.HelloReq)
	if h.Name != "Ibtissam" || h.Client != "web" {
		t.Fatalf("hello mal normalisé : %+v", h)
	}

	_, req, err = Decode([]byte(`{"type":"create_session","data":{"name":"  Mission   Orion ","maxPlayers":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := req.(*models.CreateSessionReq)
	if c.MaxPlayers != models.MaxPlayers || c.Name != "Mission Orion" {
		t.Fatalf("create_session : %+v", c)
	}

	_, req, err = Decode([]byte(`{"type":"join_session","data":{"code":"k7qx"}}`))
	if err != nil || req.(*models.JoinSessionReq).Code != "K7QX" {
		t.Fatalf("join_session : %v %v", req, err)
	}

	_, req, err = Decode([]byte(`{"type":"input","data":{"dx":1,"dy":1,"boost":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	in := req.(*models.InputReq)
	if in.DX < 0.70 || in.DX > 0.71 || !in.Boost {
		t.Fatalf("la diagonale doit être normalisée : %+v", in)
	}

	_, req, err = Decode([]byte(`{"type":"ranking"}`))
	if err != nil || req.(*models.RankingReq).By != "best" || req.(*models.RankingReq).Limit != 10 {
		t.Fatalf("ranking par défaut : %+v %v", req, err)
	}
	if typ, req, err := Decode([]byte(`{"type":"quick_join"}`)); err != nil || typ != models.MsgQuickJoin || req != nil {
		t.Fatalf("quick_join : %v %v %v", typ, req, err)
	}
}

func TestDecodeRejects(t *testing.T) {
	cases := map[string]string{
		"vide":            ``,
		"json":            `{"type":`,
		"type inconnu":    `{"type":"teleport"}`,
		"type manquant":   `{"data":{}}`,
		"pseudo court":    `{"type":"hello","data":{"name":"ab","password":"secret"}}`,
		"pseudo bizarre":  `{"type":"hello","data":{"name":"a b c","password":"secret"}}`,
		"mot de passe":    `{"type":"hello","data":{"name":"Ibtissam","password":"x"}}`,
		"5 joueurs":       `{"type":"create_session","data":{"maxPlayers":5}}`,
		"code":            `{"type":"join_session","data":{"code":"AB"}}`,
		"emote":           `{"type":"emote","data":{"id":9}}`,
		"tri inconnu":     `{"type":"ranking","data":{"by":"DROP TABLE"}}`,
		"données fausses": `{"type":"input","data":{"dx":"vite"}}`,
	}
	for name, raw := range cases {
		if _, _, err := Decode([]byte(raw)); err == nil {
			t.Errorf("%s : le message aurait dû être refusé : %s", name, raw)
		}
	}
	big := make([]byte, MaxMessageSize+1)
	if _, _, err := Decode(big); err == nil {
		t.Error("un message trop gros doit être refusé")
	}
}

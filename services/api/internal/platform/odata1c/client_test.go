package odata1c

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	onecdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/onec"
)

// metadataFixture is the shape a 1C publication answers $metadata with: the
// standard EDMX envelope, one entity set per configuration object, and two
// families this build deliberately ignores (Enum_ and DocumentJournal_).
const metadataFixture = `<?xml version="1.0" encoding="UTF-8"?>
<edmx:Edmx xmlns:edmx="http://schemas.microsoft.com/ado/2007/06/edmx" Version="1.0">
  <edmx:DataServices xmlns:m="http://schemas.microsoft.com/ado/2007/08/dataservices/metadata" m:DataServiceVersion="3.0">
    <Schema xmlns="http://schemas.microsoft.com/ado/2006/04/edm" Namespace="StandardODATA">
      <EntityContainer Name="StandardODATA" m:IsDefaultEntityContainer="true">
        <EntitySet Name="Catalog_Номенклатура" EntityType="StandardODATA.Catalog_Номенклатура"/>
        <EntitySet Name="Catalog_Склады" EntityType="StandardODATA.Catalog_Склады"/>
        <EntitySet Name="Document_ЗаказКлиента" EntityType="StandardODATA.Document_ЗаказКлиента"/>
        <EntitySet Name="InformationRegister_ЦеныНоменклатуры" EntityType="StandardODATA.InformationRegister_ЦеныНоменклатуры"/>
        <EntitySet Name="Enum_ВидыЦен" EntityType="StandardODATA.Enum_ВидыЦен"/>
        <EntitySet Name="DocumentJournal_Заказы" EntityType="StandardODATA.DocumentJournal_Заказы"/>
      </EntityContainer>
    </Schema>
  </edmx:DataServices>
</edmx:Edmx>`

// dataFixture is one answered window: a catalog row whose owner is a nested
// reference (Ref_Key + Description), a number, a boolean and a null.
const dataFixture = `{
  "odata.metadata": "https://1c.example.com/buh/odata/standard.odata/$metadata#Catalog_Номенклатура",
  "value": [
    {
      "Ref_Key": "6f0f5a54-0000-0000-0000-000000000001",
      "Description": "Кофе в зёрнах",
      "Code": "000000123",
      "Цена": 1200.5,
      "ЭтоГруппа": false,
      "Владелец": {"@odata.type": "#StandardODATA.Catalog_Номенклатура", "Ref_Key": "aaaa", "Description": "Напитки"},
      "Комментарий": null
    },
    {
      "Ref_Key": "6f0f5a54-0000-0000-0000-000000000002",
      "Description": "Чай чёрный"
    }
  ]
}`

func TestParseMetadataKeepsAnalystFamilies(t *testing.T) {
	sets, err := ParseMetadata([]byte(metadataFixture))
	if err != nil {
		t.Fatalf("parse metadata: %v", err)
	}
	want := []string{
		"Catalog_Номенклатура",
		"Catalog_Склады",
		"Document_ЗаказКлиента",
		"InformationRegister_ЦеныНоменклатуры",
	}
	if len(sets) != len(want) {
		t.Fatalf("got %d entity sets (%v), want %d", len(sets), names(sets), len(want))
	}
	for i, name := range want {
		if sets[i].Name != name {
			t.Errorf("entity set %d = %q, want %q", i, sets[i].Name, name)
		}
	}
}

func TestParseMetadataRejectsGarbage(t *testing.T) {
	if _, err := ParseMetadata([]byte("<html>not edmx</html")); err == nil {
		t.Fatal("expected a parse error for a truncated document")
	}
}

func TestParsePageFlattensRows(t *testing.T) {
	page, err := ParsePage([]byte(dataFixture))
	if err != nil {
		t.Fatalf("parse page: %v", err)
	}
	wantColumns := []string{"Ref_Key", "Description", "Code", "Владелец", "Комментарий", "Цена", "ЭтоГруппа"}
	if len(page.Columns) != len(wantColumns) {
		t.Fatalf("columns = %v, want %v", page.Columns, wantColumns)
	}
	for i, column := range wantColumns {
		if page.Columns[i] != column {
			t.Errorf("column %d = %q, want %q", i, page.Columns[i], column)
		}
	}
	if len(page.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(page.Rows))
	}

	first := page.Rows[0]
	if got := cell(first[0]); got != "6f0f5a54-0000-0000-0000-000000000001" {
		t.Errorf("Ref_Key = %q", got)
	}
	if got := cell(first[1]); got != "Кофе в зёрнах" {
		t.Errorf("Description = %q", got)
	}
	// The owner is a nested reference: both of its identifying fields must
	// survive as compact JSON.
	owner := cell(first[3])
	wantOwner := `{"@odata.type":"#StandardODATA.Catalog_Номенклатура","Ref_Key":"aaaa","Description":"Напитки"}`
	if owner != wantOwner {
		t.Errorf("owner = %q, want %q", owner, wantOwner)
	}
	if first[4] != nil {
		t.Errorf("null cell = %q, want nil", cell(first[4]))
	}
	if got := cell(first[5]); got != "1200.5" {
		t.Errorf("price = %q, want 1200.5", got)
	}
	if got := cell(first[6]); got != "false" {
		t.Errorf("boolean = %q, want false", got)
	}
	// The second row lacks the columns the first one has: they stay nil, not
	// empty strings.
	second := page.Rows[1]
	if second[2] != nil {
		t.Errorf("missing cell = %q, want nil", cell(second[2]))
	}
}

func TestClientOnlyIssuesGet(t *testing.T) {
	var (
		gotMethod string
		gotURL    string
		gotAuth   string
		calls     []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotURL = r.URL.RequestURI()
		gotAuth = r.Header.Get("Authorization")
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/odata/$metadata":
			w.Write([]byte(metadataFixture))
		default:
			w.Write([]byte(dataFixture))
		}
	}))
	defer server.Close()

	cfg := Config{URL: server.URL + "/odata", Username: "robot", Password: "secret"}
	client := NewClient()

	sets, err := client.Metadata(context.Background(), cfg)
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	if len(sets) == 0 {
		t.Fatal("metadata returned no entity sets")
	}
	if gotMethod != http.MethodGet {
		t.Errorf("metadata method = %s, want GET", gotMethod)
	}
	if gotAuth != "Basic cm9ib3Q6c2VjcmV0" {
		t.Errorf("metadata auth = %q, want basic auth for robot", gotAuth)
	}

	page, err := client.Fetch(context.Background(), cfg, "Catalog_Номенклатура", "Description eq 'Кофе'", 25, 50)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Errorf("fetch method = %s, want GET", gotMethod)
	}
	if len(page.Rows) != 2 {
		t.Errorf("fetch rows = %d, want 2", len(page.Rows))
	}
	wantQuery := "/odata/Catalog_%D0%9D%D0%BE%D0%BC%D0%B5%D0%BD%D0%BA%D0%BB%D0%B0%D1%82%D1%83%D1%80%D0%B0" +
		"?%24filter=Description+eq+%27%D0%9A%D0%BE%D1%84%D0%B5%27&%24format=json&%24skip=50&%24top=25"
	if gotURL != wantQuery {
		t.Errorf("fetch URL = %q, want %q", gotURL, wantQuery)
	}
}

func TestClientReportsFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("bad user or password"))
	}))
	defer server.Close()

	_, err := NewClient().Fetch(context.Background(), Config{URL: server.URL}, "Catalog_X", "", 1, 0)
	if !errors.Is(err, onecdom.ErrRequestFailed) {
		t.Fatalf("err = %v, want ErrRequestFailed", err)
	}
	if got := err.Error(); !strings.Contains(got, "401") || !strings.Contains(got, "bad user or password") {
		t.Errorf("error message lost the diagnosis: %q", got)
	}
}

func TestClientUnparsableMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("definitely not xml"))
	}))
	defer server.Close()

	_, err := NewClient().Metadata(context.Background(), Config{URL: server.URL})
	if !errors.Is(err, onecdom.ErrMetadataUnreadable) {
		t.Fatalf("err = %v, want ErrMetadataUnreadable", err)
	}
}

func names(sets []EntitySet) []string {
	out := make([]string, 0, len(sets))
	for _, set := range sets {
		out = append(out, set.Name)
	}
	return out
}

func cell(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

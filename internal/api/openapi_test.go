package api_test

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/helpers"

	"github.com/team6083/doc-renderer/internal/api"
	"github.com/team6083/doc-renderer/internal/testutil"
)

type contract struct {
	validator.Validator
	operations []string // "METHOD /path"
}

var loadContract = sync.OnceValues(func() (*contract, error) {
	raw, err := os.ReadFile(testutil.RepoPath("api", "openapi.yaml"))
	if err != nil {
		return nil, err
	}
	doc, err := libopenapi.NewDocument(raw)
	if err != nil {
		return nil, err
	}
	v, errs := validator.NewValidator(doc)
	if len(errs) > 0 {
		return nil, fmt.Errorf("build validator: %v", errs)
	}
	if ok, verrs := v.ValidateDocument(); !ok {
		return nil, fmt.Errorf("openapi.yaml is not valid: %v", verrs)
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		return nil, err
	}
	c := &contract{Validator: v}
	for p := model.Model.Paths.PathItems.First(); p != nil; p = p.Next() {
		for o := p.Value().GetOperations().First(); o != nil; o = o.Next() {
			c.operations = append(c.operations, strings.ToUpper(o.Key())+" "+p.Key())
		}
	}
	return c, nil
})

// checkResponse validates resp, including that its status is documented.
func checkResponse(t *testing.T, req *http.Request, resp *http.Response) {
	t.Helper()
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	_, errs := c.ValidateHttpResponse(req, resp)
	for _, e := range errs {
		if e.ValidationType != helpers.SecurityValidation {
			t.Errorf("%s %s -> %d violates openapi.yaml: %s: %s", req.Method, req.URL.Path, resp.StatusCode, e.Message, e.Reason)
		}
	}
}

func TestOpenAPIMatchesRoutes(t *testing.T) {
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	routes := api.RoutePatterns()
	slices.Sort(routes)
	slices.Sort(c.operations)
	if len(routes) == 0 || !slices.Equal(routes, c.operations) {
		t.Fatalf("routes and operations differ:\nroutes     %q\noperations %q", routes, c.operations)
	}
}

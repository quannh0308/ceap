package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

type fakeIAM struct {
	roles    map[string]*iamtypes.Role
	policies map[string]string
	created  []*iam.CreateRoleInput
}

func (f *fakeIAM) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	r, ok := f.roles[aws.ToString(in.RoleName)]
	if !ok {
		return nil, &iamtypes.NoSuchEntityException{}
	}
	return &iam.GetRoleOutput{Role: r}, nil
}

func (f *fakeIAM) CreateRole(_ context.Context, in *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	f.created = append(f.created, in)
	r := &iamtypes.Role{RoleName: in.RoleName, Arn: aws.String("arn:aws:iam::111:role" + aws.ToString(in.Path) + aws.ToString(in.RoleName))}
	f.roles[aws.ToString(in.RoleName)] = r
	return &iam.CreateRoleOutput{Role: r}, nil
}

func (f *fakeIAM) GetRolePolicy(_ context.Context, in *iam.GetRolePolicyInput, _ ...func(*iam.Options)) (*iam.GetRolePolicyOutput, error) {
	p, ok := f.policies[aws.ToString(in.RoleName)]
	if !ok {
		return nil, &iamtypes.NoSuchEntityException{}
	}
	return &iam.GetRolePolicyOutput{PolicyDocument: aws.String(url.QueryEscape(p))}, nil
}

func (f *fakeIAM) PutRolePolicy(_ context.Context, in *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	f.policies[aws.ToString(in.RoleName)] = aws.ToString(in.PolicyDocument)
	return &iam.PutRolePolicyOutput{}, nil
}

func (f *fakeIAM) ListRoles(_ context.Context, _ *iam.ListRolesInput, _ ...func(*iam.Options)) (*iam.ListRolesOutput, error) {
	out := &iam.ListRolesOutput{}
	for _, r := range f.roles {
		out.Roles = append(out.Roles, *r)
	}
	return out, nil
}

func broker() (Broker, *fakeIAM) {
	f := &fakeIAM{roles: map[string]*iamtypes.Role{}, policies: map[string]string{}}
	env := Env{Stage: "dev", Account: "111", Bucket: "ceap-dev-artifacts-111", Boundary: "arn:aws:iam::111:policy/ceap-dev-sm-boundary",
		KeyAlias: "alias/ceap-dev", CodeArn: "arn:aws:s3:::ceap-dev-artifacts-111/sagemaker-code/*", Cache: "model-cache"}
	return Broker{IAM: f, Env: env, Sleep: func(time.Duration) {}}, f
}

func TestAFamilyRoleIsMadeUnderTheBoundaryAndReachesOnlyItsOwnPrefixes(t *testing.T) {
	b, f := broker()
	got, err := b.Ensure(context.Background(), Request{Op: OpEnsure, Family: "orders_a", Recipes: []string{"r1"}})
	if err != nil || !got.Created || !strings.HasSuffix(got.RoleArn, "/ceap/dev/sm/ceap-dev-sm-orders_a") {
		t.Fatalf("want a new family role, got %+v %v", got, err)
	}
	in := f.created[0]
	if aws.ToString(in.PermissionsBoundary) != b.Env.Boundary || aws.ToString(in.Path) != "/ceap/dev/sm/" ||
		!strings.Contains(aws.ToString(in.AssumeRolePolicyDocument), `"aws:SourceAccount":"111"`) {
		t.Fatalf("the role needs the boundary, the path and the source account: %+v", in)
	}
	doc := f.policies["ceap-dev-sm-orders_a"]
	for _, want := range []string{"/sagemaker/orders_a/*", "/models/r1/*", "model-cache/*", "sagemaker-code/*"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("the policy misses %s: %s", want, doc)
		}
	}
	if strings.Contains(doc, "artifacts-111/sagemaker/*") || strings.Contains(doc, "orders_b") {
		t.Fatalf("the policy reaches past its family: %s", doc)
	}
}

func TestAnUpdateKeepsEveryRecipeAndObjectPrefixTheRoleHad(t *testing.T) {
	b, f := broker()
	ctx := context.Background()
	if _, err := b.Ensure(ctx, Request{Family: "orders_a", Recipes: []string{"r1"}, Objects: []string{"owner-bucket/images"}}); err != nil {
		t.Fatal(err)
	}
	got, err := b.Ensure(ctx, Request{Family: "orders_a", Recipes: []string{"r2"}})
	if err != nil || got.Created {
		t.Fatalf("want an update, got %+v %v", got, err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(f.policies["ceap-dev-sm-orders_a"]), &doc); err != nil {
		t.Fatal(err)
	}
	recipes, objects := granted(doc, b.Env.Bucket)
	if strings.Join(recipes, ",") != "r1,r2" || strings.Join(objects, ",") != "owner-bucket/images" {
		t.Fatalf("want r1, r2 and the object prefix kept, got %v %v", recipes, objects)
	}
	if _, err := b.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.policies["ceap-dev-sm-orders_a"], "/models/r2/*") {
		t.Fatal("reconcile dropped a recipe")
	}
}

func TestANameThatIsNotAFamilyIdIsRefused(t *testing.T) {
	b, _ := broker()
	if _, err := b.Ensure(context.Background(), Request{Family: "../x"}); err == nil {
		t.Fatal("want a refusal")
	}
}

func TestEveryAccountWideActionOfAFamilyPolicyIsAlsoInTheBoundary(t *testing.T) {
	boundary, err := os.ReadFile("../../../infra/lib/sagemaker-roles.ts")
	if err != nil {
		t.Fatal(err)
	}
	doc := FamilyPolicy(Env{Account: "111", Bucket: "b", CodeArn: "arn:aws:s3:::c/code/*", Cache: "cache"}, "fam", nil, nil)
	var wide []string
	for _, s := range doc["Statement"].([]any) {
		m := s.(map[string]any)
		if res, _ := m["Resource"].([]string); len(res) == 1 && res[0] == "*" {
			wide = append(wide, m["Action"].([]string)...)
		}
	}
	if !strings.Contains(strings.Join(wide, " "), "cloudwatch:DescribeAlarms") {
		t.Fatalf("a blue/green endpoint update with rollback alarms needs cloudwatch:DescribeAlarms: %v", wide)
	}
	for _, a := range wide {
		if !strings.Contains(string(boundary), "'"+a+"'") {
			t.Errorf("%s is granted to the family role but the boundary in sagemaker-roles.ts does not allow it", a)
		}
	}
}

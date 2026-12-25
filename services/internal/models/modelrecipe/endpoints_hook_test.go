package modelrecipe

import (
	"context"
	"strings"
	"testing"

	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

func TestTheEndpointHookAsksTheEndpointsFunctionWithoutWaiting(t *testing.T) {
	inv := &fakeInvoker{}
	if err := EndpointsAfterMove(inv, "")(context.Background(), "r", MoveRecord{SK: "MOVE#1"}); err != nil || len(inv.in) != 0 {
		t.Fatalf("no function name makes a hook that does nothing: %v %d", err, len(inv.in))
	}
	if err := EndpointsAfterMove(inv, "ceap-dev-endpoints")(context.Background(), "rev", MoveRecord{SK: "MOVE#1"}); err != nil {
		t.Fatal(err)
	}
	in := inv.in[0]
	if *in.FunctionName != "ceap-dev-endpoints" || in.InvocationType != lambdatypes.InvocationTypeEvent || !strings.Contains(string(in.Payload), `"recipeId":"rev"`) {
		t.Fatalf("%+v %s", in, in.Payload)
	}
}

// Package touch records which AWS resources a piece of work read and wrote, from the AWS SDK calls it made: the
// service, the resource name the call names, and whether the call writes. A recorder rides on the context, so only
// the calls of the work that started it are kept; a call with no recorder on its context costs one context read.
package touch

import (
	"context"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/smithy-go/middleware"
)

// MaxTouches is the most touches one recorder keeps, so a record stays small; the rest are counted, not kept.
const MaxTouches = 40

// Touch is one AWS resource a piece of work read or wrote.
type Touch struct {
	Service  string `json:"service" dynamodbav:"service"`
	Resource string `json:"resource" dynamodbav:"resource"`
	Write    bool   `json:"write,omitempty" dynamodbav:"write,omitempty"`
	// Detail is the part of the resource the call named inside it, such as an S3 key's folder.
	Detail string `json:"detail,omitempty" dynamodbav:"detail,omitempty"`
}

// Recorder keeps the touches of one piece of work, each resource and direction once.
type Recorder struct {
	mu      sync.Mutex
	touches []Touch
	dropped int
}

type recorderKey struct{}

// Start puts a new recorder on the context.
func Start(ctx context.Context) (context.Context, *Recorder) {
	r := &Recorder{}
	return context.WithValue(ctx, recorderKey{}, r), r
}

// Add records a touch on the recorder the context carries, if any.
func Add(ctx context.Context, t Touch) {
	if r, ok := ctx.Value(recorderKey{}).(*Recorder); ok && r != nil && t.Resource != "" {
		r.add(t)
	}
}

func (r *Recorder) add(t Touch) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.touches, func(x Touch) bool {
		return x.Service == t.Service && x.Resource == t.Resource && x.Write == t.Write && x.Detail == t.Detail
	}) {
		return
	}
	if len(r.touches) >= MaxTouches {
		r.dropped++
		return
	}
	r.touches = append(r.touches, t)
}

// List is the touches recorded so far, in the order they first happened.
func (r *Recorder) List() []Touch {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.touches)
}

// Middleware is an AWS SDK API option that records each call's resource on the context's recorder. Add it to a
// config's APIOptions once, and every client made from that config records.
func Middleware(stack *middleware.Stack) error {
	m := recordCall()
	if _, ok := stack.Initialize.Get("RegisterServiceMetadata"); ok {
		return stack.Initialize.Insert(m, "RegisterServiceMetadata", middleware.After)
	}
	return stack.Initialize.Add(m, middleware.Before)
}

// recordCall records a call before its input is checked, so a call the SDK refuses still shows what it meant to touch.
func recordCall() middleware.InitializeMiddleware {
	return middleware.InitializeMiddlewareFunc("CeapTouch",
		func(ctx context.Context, in middleware.InitializeInput, next middleware.InitializeHandler) (middleware.InitializeOutput, middleware.Metadata, error) {
			if r, ok := ctx.Value(recorderKey{}).(*Recorder); ok && r != nil {
				service, op := awsmiddleware.GetServiceID(ctx), awsmiddleware.GetOperationName(ctx)
				for _, t := range touchesOf(service, op, in.Parameters) {
					r.add(t)
				}
			}
			return next.HandleInitialize(ctx, in)
		})
}

var (
	readOps = regexp.MustCompile(`^(Get|Describe|List|Query|Scan|BatchGet|Head|Select|Retrieve|Search|Lookup)`)
	// sqlTable reads the tables a query names after FROM or JOIN, quoted or not, with any catalog and database parts.
	sqlTable = regexp.MustCompile(`(?i)\b(?:from|join)\s+((?:"[^"]+"|[A-Za-z_][\w$]*)(?:\.(?:"[^"]+"|[A-Za-z_][\w$]*))*)`)
	// cteName reads the names a query's WITH clause defines, which a FROM then names but which are no table.
	cteName = regexp.MustCompile(`(?i)(?:\bwith|,)\s*("[^"]+"|[A-Za-z_][\w$]*)\s+as\s*\(`)
	// nameFields are the input fields that name the resource a call works on, in the order a call is read.
	nameFields = []string{"TableName", "Bucket", "FunctionName", "JobName", "StateMachineArn", "TopicArn", "QueueUrl", "ModelId",
		"SecretId", "VectorBucketName", "IndexName", "EventBusName", "Name", "TableBucketARN"}
)

// writes is whether an operation changes what it names: everything but the reads.
func writes(op string) bool { return !readOps.MatchString(op) }

// touchesOf reads the resources one call names from its input.
func touchesOf(service, op string, params any) []Touch {
	v := reflect.ValueOf(params)
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	w := writes(op)
	switch service {
	case "Athena":
		return athenaTouches(v)
	case "S3":
		return []Touch{{Service: service, Resource: field(v, "Bucket"), Write: w, Detail: folder(field(v, "Key"))}}
	case "DynamoDB":
		if items := v.FieldByName("RequestItems"); items.IsValid() && items.Kind() == reflect.Map {
			var out []Touch
			for _, k := range items.MapKeys() {
				out = append(out, Touch{Service: service, Resource: k.String(), Write: w})
			}
			return out
		}
	case "EventBridge":
		return eventTouches(v)
	}
	for _, f := range nameFields {
		if name := field(v, f); name != "" {
			return []Touch{{Service: service, Resource: lastPart(name), Write: w}}
		}
	}
	return nil
}

// athenaTouches are the tables a started query reads; the polls that follow it name no table.
func athenaTouches(v reflect.Value) []Touch {
	q := field(v, "QueryString")
	if q == "" {
		return nil
	}
	service, detail := queryCatalog(v)
	ctes := map[string]bool{}
	for _, m := range cteName.FindAllStringSubmatch(q, -1) {
		ctes[strings.ToLower(strings.Trim(m[1], `"`))] = true
	}
	var out []Touch
	for _, m := range sqlTable.FindAllStringSubmatch(q, -1) {
		parts := strings.Split(m[1], ".")
		name := strings.Trim(parts[len(parts)-1], `"`)
		if name != "" && !strings.EqualFold(name, "unnest") && !ctes[strings.ToLower(name)] {
			out = append(out, Touch{Service: service, Resource: name, Detail: detail})
		}
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "INSERT") || strings.Contains(strings.ToUpper(q), "CREATE TABLE") {
		for i := range out[:min(1, len(out))] {
			out[i].Write = true
		}
	}
	return out
}

// queryCatalog is the service a query's tables live in: S3 Tables, with its table bucket, when the query runs on an
// S3 Tables catalog, else Athena's own catalog.
func queryCatalog(v reflect.Value) (service, detail string) {
	ctxv := v.FieldByName("QueryExecutionContext")
	for ctxv.IsValid() && ctxv.Kind() == reflect.Pointer && !ctxv.IsNil() {
		ctxv = ctxv.Elem()
	}
	if bucket, ok := strings.CutPrefix(field(ctxv, "Catalog"), "s3tablescatalog/"); ok {
		return "S3Tables", "table bucket " + bucket + ", read with Athena"
	}
	return "Athena", ""
}

// eventTouches are the event buses a PutEvents call writes.
func eventTouches(v reflect.Value) []Touch {
	entries := v.FieldByName("Entries")
	if !entries.IsValid() || entries.Kind() != reflect.Slice {
		return nil
	}
	var out []Touch
	for i := range entries.Len() {
		e := entries.Index(i)
		for e.Kind() == reflect.Pointer && !e.IsNil() {
			e = e.Elem()
		}
		out = append(out, Touch{Service: "EventBridge", Resource: cmpOr(field(e, "EventBusName"), "default"), Write: true})
	}
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// field is a string or *string field of a struct, or "".
func field(v reflect.Value, name string) string {
	if v.Kind() != reflect.Struct {
		return ""
	}
	f := v.FieldByName(name)
	if !f.IsValid() {
		return ""
	}
	if f.Kind() == reflect.Pointer {
		if f.IsNil() {
			return ""
		}
		f = f.Elem()
	}
	if f.Kind() != reflect.String {
		return ""
	}
	return f.String()
}

// lastPart is the name at the end of an ARN or a queue URL, so a node reads by its resource name.
func lastPart(s string) string {
	if i := strings.LastIndexAny(s, ":/"); i >= 0 && i < len(s)-1 && (strings.HasPrefix(s, "arn:") || strings.HasPrefix(s, "https://")) {
		return s[i+1:]
	}
	return s
}

// folder is an S3 key's top folder, without its run-specific parts, so one run's many objects read as one place.
func folder(key string) string {
	parts := strings.Split(key, "/")
	if len(parts) <= 1 {
		return ""
	}
	return strings.Join(parts[:min(1, len(parts)-1)], "/") + "/"
}

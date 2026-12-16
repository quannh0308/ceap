package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const approverGroup = "approvers"

type item = map[string]types.AttributeValue

type tableReader interface {
	Scan(ctx context.Context, in *dynamodb.ScanInput, opts ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type poolReader interface {
	ListUsers(ctx context.Context, in *cognitoidentityprovider.ListUsersInput, opts ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.ListUsersOutput, error)
	ListUsersInGroup(ctx context.Context, in *cognitoidentityprovider.ListUsersInGroupInput, opts ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.ListUsersInGroupOutput, error)
}

var objectKinds = map[string]string{"DATASET#": "VERSION#", "PROGRAM#": "VERSION#", "MODEL#": "VERSION#", "MEMO#": "V#", "REPORT#": "V#"}

func readS(it item, name string) string {
	if v, ok := it[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

// objectOf names the object a version item belongs to; any other item is no object.
func objectOf(it item) (org.ObjectRef, bool) {
	pk, sk := readS(it, "pk"), readS(it, "sk")
	for prefix, version := range objectKinds {
		if id, ok := strings.CutPrefix(pk, prefix); ok && strings.HasPrefix(sk, version) {
			return org.ObjectRef{Kind: strings.ToLower(strings.TrimSuffix(prefix, "#")), ID: id}, true
		}
	}
	return org.ObjectRef{}, false
}

func readTable(ctx context.Context, db tableReader, table string) (objs []org.ObjectRef, channels map[string]org.Channel, err error) {
	channels = map[string]org.Channel{}
	p := dynamodb.NewScanPaginator(db, &dynamodb.ScanInput{TableName: aws.String(table)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("scan %s: %w", table, err)
		}
		for _, it := range page.Items {
			if o, ok := objectOf(it); ok {
				objs = append(objs, o)
			}
			if id, ok := strings.CutPrefix(readS(it, "pk"), "NEED#"); ok && readS(it, "sk") == "OWNER" {
				channels[id] = org.Channel{Kind: readS(it, "channel"), URL: readS(it, "url"), SecretName: readS(it, "secretName")}
			}
		}
	}
	return objs, channels, nil
}

func readCatalog(ctx context.Context, db tableReader, table string) ([]org.ObjectRef, error) {
	out := []org.ObjectRef{}
	for kind, key := range map[string]string{"dataset": store.DatasetCatalogKey, "program": store.ProgramCatalogKey} {
		p := dynamodb.NewQueryPaginator(db, &dynamodb.QueryInput{TableName: aws.String(table), IndexName: aws.String(store.RunIndex),
			KeyConditionExpression:    aws.String("gsi1pk = :pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: key}}})
		for p.HasMorePages() {
			page, err := p.NextPage(ctx)
			if err != nil {
				return nil, fmt.Errorf("read the %s catalog: %w", kind, err)
			}
			for _, it := range page.Items {
				id, _, _ := strings.Cut(readS(it, "gsi1sk"), "#VERSION#")
				out = append(out, org.ObjectRef{Kind: kind, ID: id})
			}
		}
	}
	return out, nil
}

func attribute(attrs []cognitotypes.AttributeType, name string) string {
	for _, a := range attrs {
		if aws.ToString(a.Name) == name {
			return aws.ToString(a.Value)
		}
	}
	return ""
}

func readPool(ctx context.Context, idp poolReader, pool string) ([]org.PoolUser, error) {
	approvers := map[string]bool{}
	gp := cognitoidentityprovider.NewListUsersInGroupPaginator(idp, &cognitoidentityprovider.ListUsersInGroupInput{UserPoolId: aws.String(pool), GroupName: aws.String(approverGroup)})
	for gp.HasMorePages() {
		page, err := gp.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", approverGroup, err)
		}
		for _, u := range page.Users {
			approvers[attribute(u.Attributes, "sub")] = true
		}
	}
	out := []org.PoolUser{}
	up := cognitoidentityprovider.NewListUsersPaginator(idp, &cognitoidentityprovider.ListUsersInput{UserPoolId: aws.String(pool)})
	for up.HasMorePages() {
		page, err := up.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}
		for _, u := range page.Users {
			sub := attribute(u.Attributes, "sub")
			out = append(out, org.PoolUser{Sub: sub, Email: attribute(u.Attributes, "email"), Approver: approvers[sub]})
		}
	}
	return out, nil
}

func readCensus(ctx context.Context, db tableReader, idp poolReader, table, pool string) (org.Census, error) {
	objs, channels, err := readTable(ctx, db, table)
	if err != nil {
		return org.Census{}, err
	}
	catalog, err := readCatalog(ctx, db, table)
	if err != nil {
		return org.Census{}, err
	}
	people, err := readPool(ctx, idp, pool)
	if err != nil {
		return org.Census{}, err
	}
	return org.Census{Objects: objs, Catalog: catalog, Pool: people, Channels: channels}, nil
}

import * as lakeformation from 'aws-cdk-lib/aws-lakeformation';
import { Construct } from 'constructs';
import { TABLE_CATALOG } from './ingest-jobs';
import { StageConfig } from './stage-config';

export const STREAM_TABLE_PERMISSIONS = ['SELECT', 'DESCRIBE', 'INSERT', 'ALTER'];
export const JOB_TABLE_PERMISSIONS = ['SELECT', 'DESCRIBE', 'INSERT', 'DELETE', 'ALTER'];
export const JOB_DATABASE_PERMISSIONS = ['CREATE_TABLE', 'DESCRIBE', 'ALTER'];
export const READER_TABLE_PERMISSIONS = ['SELECT', 'DESCRIBE'];

export interface LakeGrant {
  config: StageConfig;
  tableBucketName: string;
  database: string;
  roleArn: string;
  permissions: string[];
  table?: string;
}

export function buildCatalogId(config: StageConfig, tableBucketName: string): string {
  return `${config.account}:${TABLE_CATALOG}/${tableBucketName}`;
}

export function grantTables(scope: Construct, id: string, grant: LakeGrant): lakeformation.CfnPrincipalPermissions {
  const catalogId = buildCatalogId(grant.config, grant.tableBucketName);
  const table = grant.table
    ? { catalogId, databaseName: grant.database, name: grant.table }
    : { catalogId, databaseName: grant.database, tableWildcard: {} };
  return new lakeformation.CfnPrincipalPermissions(scope, id, {
    catalog: grant.config.account,
    principal: { dataLakePrincipalIdentifier: grant.roleArn },
    resource: { table },
    permissions: grant.permissions,
    permissionsWithGrantOption: [],
  });
}

export function grantDatabase(scope: Construct, id: string, grant: LakeGrant): lakeformation.CfnPrincipalPermissions {
  return new lakeformation.CfnPrincipalPermissions(scope, id, {
    catalog: grant.config.account,
    principal: { dataLakePrincipalIdentifier: grant.roleArn },
    resource: { database: { catalogId: buildCatalogId(grant.config, grant.tableBucketName), name: grant.database } },
    permissions: grant.permissions,
    permissionsWithGrantOption: [],
  });
}

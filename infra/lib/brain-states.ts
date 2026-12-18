import { Duration, Validations } from 'aws-cdk-lib';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { grantGlueRuns, sizedRun } from './glue-run';
import { gateArn, gateState, gatedArgs } from './gate-state';
import { UNIT_ARG, readOwnerUnit } from './owner-unit';
import { stateTableName } from './ingest-jobs';
import { skippedReason } from './checks-workflow';
import { apiFunctionArn } from './program-schedules';
import { StageConfig } from './stage-config';

export const BRAIN_LEARN_TIMEOUT_HOURS = 12;
/** The weighted sample of 5,000,000 rows crosses the driver as about 1 GB of Arrow batches (44c proof on nyc_yellow). */
export const MAX_RESULT_SIZE = '8g';

export function brainLearnName(config: StageConfig): string {
  return `ceap-${config.stage}-brainlearn`;
}

export function outcomeScoreName(config: StageConfig): string {
  return `ceap-${config.stage}-outcomescore`;
}

export interface BrainStatesProps {
  config: StageConfig;
  brainJobName: string;
  key: kms.IKey;
}

const RECORD = { pk: "'BRAIN#' & $run.dataset", sk: '$run.record' };

/** BrainStates are the gated, sized workflows that learn a family's outcomes and score an accepted outcome's champion. */
export class BrainStates extends Construct {
  readonly learn: sfn.StateMachine;
  readonly score: sfn.StateMachine;

  constructor(scope: Construct, id: string, props: BrainStatesProps) {
    super(scope, id);
    this.learn = this.createMachine('Learn', brainLearnName(props.config), this.buildLearn(props));
    this.score = this.createMachine('Score', outcomeScoreName(props.config), this.buildScore(props));
    for (const m of [this.learn, this.score]) {
      grantGlueRuns(m.role, props.config, [props.brainJobName]);
      props.key.grantEncryptDecrypt(m);
      Validations.of(m.role).acknowledge({
        id: 'AwsSolutions-IAM5',
        reason: 'The gate Lambda is invoked by version, and X-Ray and log delivery need *.',
      });
    }
  }

  private createMachine(id: string, name: string, chain: sfn.IChainable): sfn.StateMachine {
    const logGroup = new logs.LogGroup(this, `${id}Logs`, { logGroupName: `/aws/vendedlogs/states/${name}`, retention: logs.RetentionDays.ONE_MONTH });
    return new sfn.StateMachine(this, id, {
      stateMachineName: name,
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(chain),
      timeout: Duration.hours(BRAIN_LEARN_TIMEOUT_HOURS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
  }

  private buildLearn(props: BrainStatesProps): sfn.IChainable {
    const start = this.readRun('ReadLearnRun');
    const done = this.refreshHome(props.config, 'LearnRefresh').next(new sfn.Succeed(this, 'Learned'));
    const shop = this.step(props, 'Shop', 'shop', { '--plan': '{% $string($run.plan) %}' }, done);
    const first = this.step(props, 'First', 'all', this.outcomeArgs('all'), done, '$run.capUsd');
    const learn = this.step(props, 'Learn', 'learn', this.outcomeArgs('learn'), done);
    const features = this.step(props, 'Features', 'features', this.outcomeArgs('features'), learn.start);
    const route = sfn.Choice.jsonata(this, 'Route')
      .when(sfn.Condition.jsonata("{% $run.kind = 'shop' %}"), shop.start)
      .when(sfn.Condition.jsonata("{% $run.mode in ['first', 'count'] %}"), first.start)
      .otherwise(features.start);
    return start.next(this.ownerUnit(props.config, 'LearnUnit')).next(route);
  }

  private buildScore(props: BrainStatesProps): sfn.IChainable {
    const done = this.refreshHome(props.config, 'ScoreRefresh').next(new sfn.Succeed(this, 'Scored'));
    const score = this.step(props, 'Score', 'score', this.outcomeArgs('score'), done);
    const features = this.step(props, 'ScoreFeatures', 'features', this.outcomeArgs('features'), score.start);
    return this.readRun('ReadScoreRun').next(this.ownerUnit(props.config, 'ScoreUnit')).next(features.start);
  }

  private readRun(id: string): sfn.Pass {
    return sfn.Pass.jsonata(this, id, { assign: { run: '{% $states.input %}' } });
  }

  private ownerUnit(config: StageConfig, id: string): tasks.CallAwsService {
    return readOwnerUnit(this, id, stateTableName(config), tableArn(config), "'DATASET#' & $run.dataset");
  }

  private outcomeArgs(step: string): Record<string, string> {
    return {
      '--step': step, '--spec': '{% $string($run.spec) %}', '--mode': '{% $run.mode %}', '--run': '{% $states.context.Execution.Name %}',
      '--conf': `spark.driver.maxResultSize=${MAX_RESULT_SIZE}`,
    };
  }

  /** step is one gated Glue run of the brain job, sized by the plan; a refusal or a failure is written on the run's item. */
  private step(props: BrainStatesProps, id: string, key: string, args: Record<string, string>, next: sfn.IChainable, capUsd?: string): { start: sfn.IChainable } {
    const s = `$run.steps.${key}`;
    const gate = gateState(this, id, lambda.Function.fromFunctionArn(this, `${id}Gate`, gateArn(props.config)), {
      step: `brain ${key}`, job: props.brainJobName, workers: `{% ${s}.workers %}`, workerType: `{% ${s}.workerType %}`,
      timeoutMinutes: `{% ${s}.minutes %}`, capUsd, record: RECORD,
      executionClass: `{% $exists(${s}.class) ? ${s}.class : 'STANDARD' %}`,
    });
    const run = sizedRun(this, `${id}Run`, {
      job: props.brainJobName, workers: `${s}.workers`, minutes: `${s}.minutes`, workerType: `${s}.workerType`,
      executionClass: `$exists(${s}.class) ? ${s}.class : 'STANDARD'`,
      args: { ...args, '--unit': UNIT_ARG, ...gatedArgs(`brain ${key}`, RECORD) },
    });
    const failed = this.recordFailure(props.config, `${id}Failed`, `the brain ${key} step`);
    gate.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    run.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    gate.next(run).next(next);
    return { start: gate };
  }

  /** recordFailure keeps why a step stopped on the run's FIRST# or OUTCOME# item, leaving its costs in place. */
  private recordFailure(config: StageConfig, id: string, step: string): sfn.Chain {
    const refused = "$states.input.Error = 'BudgetRefused'";
    const glue = "($c := $exists($states.input.Cause) ? $string($states.input.Cause) : ''; $contains($c, '\"ErrorMessage\"') ? $substring($string($parse($c).ErrorMessage), 0, 400) : '')";
    const reason = `(${glue} != '' ? '${step} failed: ' & ${glue} : ${skippedReason(step).slice(3, -3)})`;
    const body = `{% $string({'state': ${refused} ? 'refused' : 'error', 'mode': $run.mode, 'reason': ${reason},`
      + " 'capUsd': $exists($run.capUsd) ? $run.capUsd : 0, 'estimateUsd': $sum($each($run.steps, function($v) { $v.workers * ($v.workerType = 'G.2X' ? 2 : 1) * $v.minutes / 60 * ($v.class = 'FLEX' ? 0.29 : 0.44) }))}) %}";
    const write = tasks.CallAwsService.jsonata(this, id, {
      service: 'dynamodb',
      action: 'updateItem',
      iamResources: [tableArn(config)],
      iamAction: 'dynamodb:UpdateItem',
      parameters: {
        TableName: stateTableName(config),
        Key: "{% {'pk': {'S': 'BRAIN#' & $run.dataset}, 'sk': {'S': $run.record}} %}",
        UpdateExpression: 'SET body = :b, #at = :t',
        ExpressionAttributeNames: { '#at': 'at' },
        ExpressionAttributeValues: { ':b': { S: body }, ':t': { S: '{% $states.context.State.EnteredTime %}' } },
      },
    });
    return sfn.Chain.start(write).next(new sfn.Succeed(this, `${id}Recorded`));
  }

  private refreshHome(config: StageConfig, id: string): tasks.CallAwsService {
    return tasks.CallAwsService.jsonata(this, id, {
      service: 'lambda',
      action: 'invoke',
      iamResources: [apiFunctionArn(config)],
      iamAction: 'lambda:InvokeFunction',
      parameters: { FunctionName: apiFunctionArn(config), InvocationType: 'Event', Payload: "{% $string({'refreshHome': $run.dataset}) %}" },
    });
  }
}

function tableArn(config: StageConfig): string {
  return `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
}

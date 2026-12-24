import { Duration } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

/** The candidate Map runs at most this many fits at once; the SageMaker slots hold each instance type to its quota. */
export const CANDIDATE_CONCURRENCY = 4;
/** A SageMaker start that hits ResourceLimitExceeded retries at 30 s, 2 min and 8 min, then fails the candidate. */
export const CAPACITY_RETRY = { interval: 30, backoff: 4, attempts: 3 };
export const CAPACITY_ERRORS = ['SageMaker.ResourceLimitExceededException', 'SageMaker.ResourceLimitExceeded'];
export const TRAIN_JOB_TASK = 'sagemaker_train';
const RECORD = { pk: "'RECIPE#' & $input.recipeId", sk: "'RUN#' & $input.flow & '#' & $input.runId" };

export function sageMakerJobArn(config: StageConfig): string {
  return `arn:aws:sagemaker:${config.region}:${config.account}:training-job/ceap-${config.stage}-*`;
}

export function familyRoleArn(config: StageConfig): string {
  return `arn:aws:iam::${config.account}:role/ceap/${config.stage}/sm/*`;
}

export function appRoleArn(config: StageConfig): string {
  return `arn:aws:iam::${config.account}:role/ceap/${config.stage}/app/*`;
}

/** grantTrainingJobs lets a recipe machine start, watch and stop CEAP's own training jobs with a family or app role. */
export function grantTrainingJobs(machine: sfn.StateMachine, config: StageConfig): void {
  machine.addToRolePolicy(new iam.PolicyStatement({
    actions: ['sagemaker:CreateTrainingJob', 'sagemaker:DescribeTrainingJob', 'sagemaker:StopTrainingJob', 'sagemaker:AddTags'],
    resources: [sageMakerJobArn(config)],
  }));
  machine.addToRolePolicy(new iam.PolicyStatement({
    actions: ['iam:PassRole'], resources: [familyRoleArn(config), appRoleArn(config)],
    conditions: { StringEquals: { 'iam:PassedToService': 'sagemaker.amazonaws.com' } },
  }));
  machine.addToRolePolicy(new iam.PolicyStatement({
    actions: ['events:PutTargets', 'events:PutRule', 'events:DescribeRule'],
    resources: [`arn:aws:events:${config.region}:${config.account}:rule/StepFunctionsGetEventsForSageMakerTrainingJobsRule`],
  }));
}

/**
 * CandidateStates is the train block's path when the backend rule picks candidates: a preflight of the whole run's
 * estimate, then a Map that reserves, fits and settles each candidate, then the Glue judge step through the next state.
 * Today's Glue train path never enters it.
 */
export class CandidateStates extends Construct {
  readonly chain: sfn.IChainable;

  constructor(scope: Construct, id: string, private readonly blockRun: lambda.IFunction,
    private readonly gate: lambda.IFunction, judge: sfn.IChainable, failed: sfn.IChainable) {
    super(scope, id);
    const preflight = tasks.LambdaInvoke.jsonata(this, 'Preflight', {
      lambdaFunction: gate,
      payload: sfn.TaskInput.fromObject({ op: 'preflight', unit: '{% $unit %}', step: '{% $prep.preflight.step %}', usd: '{% $prep.preflight.usd %}',
        timeoutMinutes: '{% $prep.preflight.minutes %}', record: { pk: `{% ${RECORD.pk} %}`, sk: `{% ${RECORD.sk} %}` } }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
      outputs: '{% $states.input %}',
    });
    preflight.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const map = sfn.Map.jsonata(this, 'EachCandidate', {
      items: sfn.ProvideItems.jsonata('{% $prep.candidates %}'),
      maxConcurrency: CANDIDATE_CONCURRENCY,
      assign: { candidates: '{% $states.result %}' },
      outputs: '{% $states.input %}',
    });
    map.itemProcessor(this.candidate());
    map.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const withCandidates = sfn.Pass.jsonata(this, 'JudgeArgs', {
      assign: { prep: "{% $merge([$prep, {'args': $merge([$prep.args, {'--candidates': $string($candidates)}])}]) %}" },
    });
    this.chain = preflight.next(map).next(withCandidates).next(judge);
  }

  private settle(id: string): tasks.LambdaInvoke {
    const s = tasks.LambdaInvoke.jsonata(this, id, {
      lambdaFunction: this.gate,
      payload: sfn.TaskInput.fromObject({ op: 'settle', reservation: '{% $candidateReservation %}', cost: '{% $fit.costUsd %}', step: '{% $item.step %}',
        record: { pk: `{% ${RECORD.pk} %}`, sk: `{% ${RECORD.sk} %}` } }),
      outputs: '{% $fit %}',
    });
    s.addRetry({ errors: [sfn.Errors.ALL], interval: Duration.seconds(2), maxAttempts: 3 });
    return s;
  }

  private candidate(): sfn.IChainable {
    const begin = sfn.Pass.jsonata(this, 'ReadCandidate', { assign: { item: '{% $states.input %}', candidateReservation: '' } });
    const reserve = tasks.LambdaInvoke.jsonata(this, 'ReserveCandidate', {
      lambdaFunction: this.gate,
      payload: sfn.TaskInput.fromObject({ op: 'reserve', unit: '{% $unit %}', kind: '{% $item.gateKind %}', step: '{% $item.step %}', usd: '{% $item.usd %}',
        timeoutMinutes: '{% $item.minutes %}', record: { pk: `{% ${RECORD.pk} %}`, sk: `{% ${RECORD.sk} %}` } }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
      assign: { candidateReservation: '{% $states.result.Payload.reservation %}' },
      outputs: '{% $item %}',
    });
    const refused = sfn.Pass.jsonata(this, 'CandidateRefused', {
      outputs: "{% {'id': $item.id, 'learner': $item.learner, 'backend': $item.backend, 'status': 'failed', 'reason': $states.input.Cause, 'costUsd': 0} %}",
    });
    reserve.addCatch(refused, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    return begin.next(reserve).next(this.fit());
  }

  /** fit is a SageMaker training job for a SageMaker candidate and a blockrun task for any other, each then settled. */
  private fit(): sfn.IChainable {
    const settleFit = this.settle('SettleCandidate');
    const settleFail = this.settle('SettleFailedCandidate');
    const failedFit = sfn.Pass.jsonata(this, 'CandidateFailed', {
      assign: { fit: "{% {'id': $item.id, 'learner': $item.learner, 'backend': $item.backend, 'status': 'failed', 'reason': $states.input.Cause, 'costUsd': 0} %}" },
    });
    failedFit.next(settleFail);
    const trainJob = new sfn.CustomState(this, 'TrainJob', {
      stateJson: {
        Type: 'Task', Resource: 'arn:aws:states:::sagemaker:createTrainingJob.sync',
        Arguments: '{% $item.job %}',
        Retry: [{ ErrorEquals: CAPACITY_ERRORS, IntervalSeconds: CAPACITY_RETRY.interval, BackoffRate: CAPACITY_RETRY.backoff, MaxAttempts: CAPACITY_RETRY.attempts }],
        Assign: { fit: "{% {'id': $item.id, 'learner': $item.learner, 'backend': $item.backend, 'status': 'fit', 'billableS': $states.result.BillableTimeInSeconds, 'costUsd': $item.usd * $states.result.BillableTimeInSeconds / ($item.minutes * 60), 'jobArn': $states.result.TrainingJobArn} %}" },
      },
    });
    trainJob.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    trainJob.next(settleFit);
    const task = tasks.LambdaInvoke.jsonata(this, 'CandidateTask', {
      lambdaFunction: this.blockRun,
      payload: sfn.TaskInput.fromObject({ op: 'task', task: '{% $item.task %}', candidate: '{% $item %}', input: '{% $input %}', execution: '{% $exec %}' }),
      assign: { fit: '{% $states.result.Payload.result %}' },
      retryOnServiceExceptions: true,
    });
    task.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    task.next(settleFit);
    return new sfn.Choice(this, 'CandidateKind', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata(`{% $item.task = '${TRAIN_JOB_TASK}' %}`), trainJob)
      .otherwise(task);
  }
}

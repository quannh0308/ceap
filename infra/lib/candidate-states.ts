import { Duration } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { embedMachineName } from './embed-job';
import { GLUE_RUN_SIZE, RECIPE_RETRY, TRANSIENT_ERRORS } from './recipe-states';
import { StageConfig } from './stage-config';

/** The candidate Map runs at most this many fits at once; the SageMaker slots hold each instance type to its quota. */
export const CANDIDATE_CONCURRENCY = 4;
/** A SageMaker start that hits ResourceLimitExceeded retries at 30 s, 2 min and 8 min, then fails the candidate. */
export const CAPACITY_RETRY = { interval: 30, backoff: 4, attempts: 3 };
export const CAPACITY_ERRORS = ['SageMaker.ResourceLimitExceededException', 'SageMaker.ResourceLimitExceeded'];
/**
 * A SageMaker call that throttles or fails inside the service is tried again after base x 2^n seconds, capped, with full
 * jitter, up to attempts times. Step Functions reports most of them as the generic SageMaker.AmazonSageMakerException,
 * so the error code in the cause decides; any other error fails the candidate at once.
 */
export const SAGEMAKER_RETRY = { base: 5, cap: 120, attempts: 6 };
export const SAGEMAKER_RETRYABLE_ERRORS = ['SageMaker.ThrottlingException', 'SageMaker.InternalFailure', 'SageMaker.ServiceUnavailable', 'SageMaker.InternalServerError'];
export const SAGEMAKER_RETRYABLE_CODES = ['ThrottlingException', 'ResourceLimitExceeded', 'ThrottlingError', 'RequestLimitExceeded', 'TooManyRequestsException', 'InternalFailure', 'InternalServerError', 'ServiceUnavailable',
  'Could not assume role'];
export const SAGEMAKER_GENERIC_ERROR = 'SageMaker.AmazonSageMakerException';
export const TRAIN_JOB_TASK = 'sagemaker_train';
export const EMBED_TASK = 'embed';
export const APP_TRAIN_TASK = 'app_sagemaker';
export const APP_SCORES_TASK = 'app_scores';
/**
 * TRAIN_FIT is a finished training job's fit: its billable seconds when the job reports them as a number, else its
 * end time less its start time (epoch seconds or ISO text), else 0; billableSource says which one, and the cost is
 * the estimate's share of the reserved time.
 */
export const TRAIN_FIT = "{% ($r := $states.result; $ms := function($t) { $type($t) = 'number' ? ($t < 100000000000 ? $t * 1000 : $t) : ($type($t) = 'string' ? $toMillis($t) : null) }; "
  + "$b := $type($r.BillableTimeInSeconds) = 'number' ? $r.BillableTimeInSeconds : null; $end := $ms($r.TrainingEndTime); $begin := $ms($r.TrainingStartTime); "
  + "$w := ($type($end) = 'number' and $type($begin) = 'number') ? ($end - $begin) / 1000 : null; "
  + "$src := $type($b) = 'number' ? 'billable' : ($type($w) = 'number' ? 'start_end' : 'none'); $sec := $src = 'billable' ? $b : ($src = 'start_end' ? $w : 0); "
  + "{'id': $item.id, 'learner': $item.learner, 'backend': $item.backend, 'status': 'fit', 'billableS': $sec, "
  + "'billableSource': $src, 'costUsd': $item.usd * $sec / ($item.minutes * 60), 'jobArn': $r.TrainingJobArn}) %}";
/** A pooled candidate waits for a SageMaker slot once a minute for up to 30 minutes. */
export const SLOT_WAIT = { interval: 60, attempts: 30 };
const RECORD = { pk: "'RECIPE#' & $input.recipeId", sk: "'RUN#' & $input.flow & '#' & $input.runId" };

export function sageMakerJobArn(config: StageConfig): string {
  return `arn:aws:sagemaker:${config.region}:${config.account}:training-job/ceap-${config.stage}-*`;
}

export function embedMachineArn(config: StageConfig): string {
  return `arn:aws:states:${config.region}:${config.account}:stateMachine:${embedMachineName(config)}`;
}

/** grantEmbedRuns lets a recipe machine run the embed machine and wait for it. */
export function grantEmbedRuns(machine: sfn.StateMachine, config: StageConfig): void {
  machine.addToRolePolicy(new iam.PolicyStatement({ actions: ['states:StartExecution'], resources: [embedMachineArn(config)] }));
  machine.addToRolePolicy(new iam.PolicyStatement({
    actions: ['states:DescribeExecution', 'states:StopExecution'],
    resources: [`arn:aws:states:${config.region}:${config.account}:execution:${embedMachineName(config)}:*`],
  }));
  machine.addToRolePolicy(new iam.PolicyStatement({
    actions: ['events:PutTargets', 'events:PutRule', 'events:DescribeRule'],
    resources: [`arn:aws:events:${config.region}:${config.account}:rule/StepFunctionsGetEventsForStepFunctionsExecutionRule`],
  }));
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
    private readonly gate: lambda.IFunction, judge: sfn.IChainable, failed: sfn.IChainable, private readonly embedMachine: string) {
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
    preflight.next(this.exportRun(map, failed));
    map.next(withCandidates).next(judge);
    this.chain = preflight;
  }

  private gateCall(id: string, payload: Record<string, unknown>, assign?: Record<string, string>): tasks.LambdaInvoke {
    return tasks.LambdaInvoke.jsonata(this, id, {
      assign,
      lambdaFunction: this.gate,
      payload: sfn.TaskInput.fromObject({ ...payload, record: { pk: `{% ${RECORD.pk} %}`, sk: `{% ${RECORD.sk} %}` } }),
      taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
      outputs: '{% $states.input %}',
    });
  }

  /** exportRun is the Glue run that writes a SageMaker candidate's training windows, reserved and settled at the gate. */
  private exportRun(map: sfn.IChainable, failed: sfn.IChainable): sfn.IChainable {
    const reserve = this.gateCall('GateExport', { op: 'reserve', unit: '{% $unit %}', kind: 'glue', step: '{% $prep.export.gate.step %}',
      usd: '{% $prep.export.gate.usd %}', timeoutMinutes: '{% $prep.export.gate.minutes %}' }, { exportReservation: '{% $states.result.Payload.reservation %}' });
    reserve.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    const settleBody = { op: 'settle', reservation: '{% $exportReservation %}', cost: '{% $prep.export.gate.usd %}', step: '{% $prep.export.gate.step %}' };
    const settle = this.gateCall('SettleExport', { ...settleBody, glueRun: '{% $exportRun %}' });
    const settleFailed = this.gateCall('SettleFailedExport', settleBody);
    for (const t of [settle, settleFailed]) {
      t.addRetry({ errors: [sfn.Errors.ALL], interval: Duration.seconds(2), maxAttempts: 3 });
    }
    settleFailed.addCatch(failed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    settleFailed.next(failed);
    const run = new sfn.CustomState(this, 'RunExport', {
      stateJson: {
        Type: 'Task', Resource: 'arn:aws:states:::glue:startJobRun.sync',
        Arguments: '{% $merge([{"JobName": $prep.job, "Arguments": $prep.export.args}, $exists($prep.export.size) ? {"WorkerType": $prep.export.size.workerType, "NumberOfWorkers": $prep.export.size.workers, "Timeout": $prep.export.size.timeoutMinutes} : {}]) %}',
        Retry: [{ ErrorEquals: TRANSIENT_ERRORS, IntervalSeconds: RECIPE_RETRY.interval, BackoffRate: RECIPE_RETRY.backoff, MaxAttempts: RECIPE_RETRY.attempts }],
        Assign: { exportRun: GLUE_RUN_SIZE },
        Output: '{% $states.input %}',
      },
    });
    run.addCatch(settleFailed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    reserve.next(run).next(settle).next(map);
    return new sfn.Choice(this, 'ExportKind', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata('{% $exists($prep.export) %}'), reserve)
      .otherwise(map);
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
    const begin = sfn.Pass.jsonata(this, 'ReadCandidate', { assign: { item: '{% $states.input %}', candidateReservation: '', smTries: 0 } });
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
    failedFit.next(this.releaseSlot('ReleaseFailedSlot', 'FailedSlotHeld', settleFail));
    const trainJob = this.trainJob(failedFit);
    trainJob.next(this.appScores(this.releaseSlot('ReleaseSlot', 'SlotHeld', settleFit), failedFit));
    const task = tasks.LambdaInvoke.jsonata(this, 'CandidateTask', {
      lambdaFunction: this.blockRun,
      payload: sfn.TaskInput.fromObject({ op: 'task', task: '{% $item.task %}', candidate: '{% $item %}', input: '{% $input %}', execution: '{% $exec %}' }),
      assign: { fit: '{% $states.result.Payload.result %}' },
      retryOnServiceExceptions: true,
    });
    task.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    task.next(this.embedRun(settleFit, failedFit, trainJob));
    const takeSlot = this.slotTask('TakeSlot', 'slot_take', { slot: '{% $states.result.Payload.result %}' });
    takeSlot.addRetry({ errors: ['SlotsBusy'], interval: Duration.seconds(SLOT_WAIT.interval), maxAttempts: SLOT_WAIT.attempts, backoffRate: 1 });
    const waitFailed = sfn.Pass.jsonata(this, 'SlotWaitFailed', {
      assign: { fit: "{% {'id': $item.id, 'learner': $item.learner, 'backend': $item.backend, 'status': 'failed', 'reason': 'waited for a SageMaker slot for 30 minutes', 'costUsd': 0} %}" },
    });
    waitFailed.next(settleFail);
    takeSlot.addCatch(waitFailed, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    takeSlot.next(trainJob);
    const pooled = new sfn.Choice(this, 'SlotPooled', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata('{% $exists($item.pool) %}'), takeSlot)
      .otherwise(trainJob);
    return new sfn.Choice(this, 'CandidateKind', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata(`{% $item.task = '${TRAIN_JOB_TASK}' %}`), pooled)
      .otherwise(task);
  }

  /** trainJob is the SageMaker training job of a candidate: capacity and throttle retries, then its fit or its failure. */
  private trainJob(failedFit: sfn.IChainable): sfn.CustomState {
    const trainJob = new sfn.CustomState(this, 'TrainJob', {
      stateJson: {
        Type: 'Task', Resource: 'arn:aws:states:::sagemaker:createTrainingJob.sync',
        Arguments: '{% $item.job %}',
        Retry: [
          { ErrorEquals: CAPACITY_ERRORS, IntervalSeconds: CAPACITY_RETRY.interval, BackoffRate: CAPACITY_RETRY.backoff, MaxAttempts: CAPACITY_RETRY.attempts },
          { ErrorEquals: SAGEMAKER_RETRYABLE_ERRORS, IntervalSeconds: SAGEMAKER_RETRY.base, BackoffRate: 2, MaxAttempts: SAGEMAKER_RETRY.attempts,
            MaxDelaySeconds: SAGEMAKER_RETRY.cap, JitterStrategy: 'FULL' },
        ],
        Assign: { fit: TRAIN_FIT },
      },
    });
    trainJob.addCatch(this.sageMakerRetry(trainJob, failedFit), { errors: [SAGEMAKER_GENERIC_ERROR], outputs: '{% $states.errorOutput %}' });
    trainJob.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    return trainJob;
  }

  /** sageMakerRetry tries a SageMaker call again when its error code is a throttle or a service fault, else fails the fit. */
  private sageMakerRetry(call: sfn.IChainable, failedFit: sfn.IChainable): sfn.IChainable {
    const codes = SAGEMAKER_RETRYABLE_CODES.map((c) => `$contains($states.input.Cause, '${c}')`).join(' or ');
    const wait = new sfn.CustomState(this, 'SageMakerWait', {
      stateJson: { Type: 'Wait', Seconds: `{% $round($random() * $min([${SAGEMAKER_RETRY.cap}, ${SAGEMAKER_RETRY.base} * $power(2, $smTries)])) + 1 %}` },
    });
    wait.next(call);
    const again = sfn.Pass.jsonata(this, 'SageMakerAgain', { assign: { smTries: '{% $smTries + 1 %}' } }).next(wait);
    return new sfn.Choice(this, 'SageMakerRetryable', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata(`{% $smTries < ${SAGEMAKER_RETRY.attempts} and $exists($states.input.Cause) and (${codes}) %}`), again)
      .otherwise(failedFit);
  }

  /** embedRun runs the embed machine an embed task planned and waits for it, since a Bedrock batch can take hours. */
  private embedRun(settleFit: sfn.IChainable, failedFit: sfn.IChainable, trainJob: sfn.IChainable): sfn.IChainable {
    const run = new sfn.CustomState(this, 'EmbedRun', {
      stateJson: {
        Type: 'Task', Resource: 'arn:aws:states:::states:startExecution.sync:2',
        Arguments: { StateMachineArn: this.embedMachine, Input: '{% $fit.input %}' },
        Assign: { fit: "{% $merge([$fit, {'status': 'fit', 'embedded': $states.result.Output}]) %}" },
      },
    });
    run.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    run.next(settleFit);
    return new sfn.Choice(this, 'EmbedKind', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata(`{% $item.task = '${EMBED_TASK}' %}`), run)
      .when(sfn.Condition.jsonata(`{% $item.task = '${APP_TRAIN_TASK}' %}`), this.appJob(trainJob))
      .otherwise(settleFit);
  }

  /** appJob trains an app candidate with the job its blockrun task checked (isolated, its install's role) in the same training job state. */
  /** appScores copies a trained app's scores to its candidate's scoresKey, or marks it failed when it wrote none. */
  private appScores(next: sfn.IChainable, failedFit: sfn.IChainable): sfn.IChainable {
    const copy = tasks.LambdaInvoke.jsonata(this, 'AppScores', {
      lambdaFunction: this.blockRun,
      payload: sfn.TaskInput.fromObject({ op: 'task', task: APP_SCORES_TASK, candidate: '{% $item %}', input: '{% $input %}', execution: '{% $exec %}' }),
      assign: { fit: '{% $merge([$fit, $states.result.Payload.result]) %}' },
      retryOnServiceExceptions: true,
    });
    copy.addCatch(failedFit, { errors: [sfn.Errors.ALL], outputs: '{% $states.errorOutput %}' });
    copy.next(next);
    return new sfn.Choice(this, 'AppTrained', { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata(`{% $item.task = '${APP_TRAIN_TASK}' %}`), copy)
      .otherwise(next);
  }

  private appJob(trainJob: sfn.IChainable): sfn.IChainable {
    return sfn.Pass.jsonata(this, 'AppJob', { assign: { item: "{% $merge([$item, {'job': $fit.job}]) %}" } }).next(trainJob);
  }

  private slotTask(id: string, task: string, assign?: Record<string, string>): tasks.LambdaInvoke {
    return tasks.LambdaInvoke.jsonata(this, id, {
      assign,
      lambdaFunction: this.blockRun,
      payload: sfn.TaskInput.fromObject({ op: 'task', task, candidate: '{% $item %}', input: '{% $input %}', execution: '{% $exec %}' }),
      retryOnServiceExceptions: true,
      outputs: '{% $states.input %}',
    });
  }

  /** releaseSlot ends a pooled candidate's slot lease before its settle; a lost release only waits out the lease. */
  private releaseSlot(id: string, choiceId: string, next: sfn.IChainable): sfn.IChainable {
    const release = this.slotTask(id, 'slot_release');
    release.addRetry({ errors: [sfn.Errors.ALL], interval: Duration.seconds(2), maxAttempts: 3 });
    release.addCatch(next, { errors: [sfn.Errors.ALL], outputs: '{% $states.input %}' });
    release.next(next);
    return new sfn.Choice(this, choiceId, { queryLanguage: sfn.QueryLanguage.JSONATA })
      .when(sfn.Condition.jsonata('{% $exists($item.pool) %}'), release)
      .otherwise(next);
  }
}

export const WORDS: Record<string, string> = {
  ask: 'Ask',
  auto_fill: 'Auto-fill',
  enrich: 'Enrich',
  fix: 'Fix',
  hold: 'Hold',
  route: 'Route',
  none: 'No action fits',
  dry_run: 'Practice run',
  live: 'Real run',
  replay: 'Practice on replayed answers',
  running: 'Running',
  awaiting_approval: 'Waits for approval',
  rejected: 'Rejected',
  succeeded: 'Finished',
  partially_succeeded: 'Finished, some actions failed',
  failed: 'Failed',
  treated: 'Acted on',
  holdout: 'Control group',
  chosen: 'Chosen',
  allowed: 'Waiting to send',
  deferred: 'Over today\u2019s budget',
  held_out: 'Control group',
  sending: 'Sending',
  executed: 'Done',
  PENDING_UPLOAD: 'Waiting for the file',
  LISTING: 'Listing the source',
  ESTIMATED: 'Waiting for your start',
  COPYING: 'Copying',
  INGESTING: 'Loading',
  PROFILING: 'Reading the columns',
  READY: 'Ready',
  FAILED: 'Failed',
  NONE: 'Not read yet',
  PROPOSED: 'Needs your check',
  NEEDS_INPUT: 'Needs your input',
  CONFIRMED: 'Confirmed',
  ok: 'Result ready',
  insufficient_data: 'Waiting for outcomes',
  cooldown: 'Asked recently',
  'exclude:discontinued': 'Discontinued',
  'exclude:not_delivered': 'Not delivered',
  'exclude:too_recent': 'Too recent',
  description_present_and_correct: 'A correct description',
  answered: 'An answer',
  loss_vs_holdout: 'Less fraud loss',
  time_to_fix: 'Faster fixes',
  asks_per_owner_per_day: 'Asks per owner each day',
  asks_per_person_per_day: 'Asks per person each day',
  api_spend_usd_per_day: 'Paid lookups each day (USD)',
  holds_per_day: 'Holds each day',
  job_reruns_concurrent: 'Reruns at the same time',
  job_reruns_per_day: 'Reruns each day',
  executor_missing: 'The action is not connected',
  channel_not_connected: 'The channel is not connected',
  not_worth_cost: 'Costs more than it is worth',
  over_budget: 'Over today\u2019s budget',
  over_run_limit: 'Over the calls one run may make',
  app_not_installed: 'The app is not installed',
  app_failed: 'The app did not answer',
  no_record: 'No row to look it up from',
  masked_none_correct: 'No hidden value came back right',
  no_fill_no_passages: 'No passage found',
  no_fill_bad_reply: 'The model reply was not usable',
  no_fill_ungrounded: 'Not grounded in a passage',
  no_fill_no_answer: 'The passages do not say',
  no_fill_below_threshold: 'Not sure enough',
  no_passages: 'No passage found',
  bad_reply: 'The model reply was not usable',
  ungrounded: 'Not grounded in a passage',
  no_answer: 'The passages do not say',
  below_threshold: 'Not sure enough',
  email: 'Email',
  sms: 'Text message',
  push: 'Push notification',
  webhook: 'Webhook',
  start_run: 'Start a real run',
  approve_run: 'Approve a run',
  candidate: 'Candidate',
  champion: 'In use',
  retired: 'Retired',
  key: 'Key',
  time: 'Time',
  pii: 'Personal data',
};

function toSentence(term: string): string {
  const text = term.replace(/^[a-z]+:(?=[a-zA-Z])/, '').replace(/[_:\-/]+/g, ' ').replace(/\s+/g, ' ').trim();
  if (text === '') return 'Unknown';
  const lower = text === text.toUpperCase() ? text.toLowerCase() : text;
  return lower.charAt(0).toUpperCase() + lower.slice(1);
}

export function label(term: string): string {
  return WORDS[term] ?? toSentence(term);
}

export function lower(term: string): string {
  const text = label(term);
  return text.charAt(0).toLowerCase() + text.slice(1);
}

export const ACRONYMS: Record<string, string> = {
  api: 'API', csv: 'CSV', fhv: 'FHV', github: 'GitHub', hdfs: 'HDFS', ibm: 'IBM', id: 'ID', mcp: 'MCP', noaa: 'NOAA', nyc: 'NYC', paysim: 'PaySim', sms: 'SMS',
  sql: 'SQL', tlc: 'TLC', uci: 'UCI', url: 'URL',
};

export function familyName(id: string): string {
  return id.split(/[_\s]+/).filter(Boolean).map((w) => ACRONYMS[w.toLowerCase()] ?? w.charAt(0).toUpperCase() + w.slice(1)).join(' ');
}

/** nameCase spells the known short names of a family name the way they are written, such as "Ibm Telco Churn" as "IBM Telco Churn". */
export function nameCase(name: string): string {
  return name.split(' ').map((w) => ACRONYMS[w.toLowerCase()] ?? w).join(' ');
}

export function readableName(id: string): string {
  return toSentence(id.replace(/-/g, ' ')).split(' ').map((w) => ACRONYMS[w.toLowerCase()] ?? w).join(' ');
}

/** COLUMN_WORDS name the columns that owner text often quotes by their raw name; any other snake_case name reads as words. */
const COLUMN_WORDS: Record<string, string> = {
  tip_amount: 'tip',
  fare_amount: 'fare',
  total_amount: 'total paid',
  payment_type: 'payment type',
  passenger_count: 'passengers',
  trip_distance: 'trip distance',
  tpep_pickup_datetime: 'pickup time',
  tpep_dropoff_datetime: 'drop-off time',
  pickup_datetime: 'pickup time',
  dropoff_datetime: 'drop-off time',
  pu_location_id: 'pickup zone',
  do_location_id: 'drop-off zone',
  pulocationid: 'pickup zone',
  dolocationid: 'drop-off zone',
  ratecodeid: 'rate code',
  store_and_fwd_flag: 'stored-and-sent flag',
  mta_tax: 'MTA tax',
  improvement_surcharge: 'improvement surcharge',
  congestion_surcharge: 'congestion surcharge',
  tolls_amount: 'tolls',
  template_id: 'log template',
  use_chip: 'card use',
  k_symbol: 'payment purpose',
  is_fraud: 'fraud',
  name_orig: 'sender account',
  name_dest: 'receiver account',
  oldbalance_org: 'sender balance before',
  newbalance_orig: 'sender balance after',
  oldbalance_dest: 'receiver balance before',
  newbalance_dest: 'receiver balance after',
  is_probe: 'test row flag',
  by_value: 'by value',
};

/** VALUE_WORDS translate the code values of known public datasets: the Czech bank (Berka) codes and the TLC payment types. */
const VALUE_WORDS: Record<string, string> = {
  'VYBER KARTOU': 'card withdrawal',
  'PREVOD Z UCTU': 'transfer in from another bank',
  'PREVOD NA UCET': 'transfer out to another bank',
  'SANKC. UROK': 'penalty interest',
  'POPLATEK MESICNE': 'monthly statement',
  'POPLATEK TYDNE': 'weekly statement',
  'POPLATEK PO OBRATU': 'statement after each transaction',
  PRIJEM: 'money in',
  VYDAJ: 'money out',
  VYBER: 'cash withdrawal',
  VKLAD: 'cash deposit',
  POJISTNE: 'insurance payment',
  SLUZBY: 'statement fee',
  UROK: 'interest',
  SIPO: 'household bill',
  DUCHOD: 'pension',
  UVER: 'loan payment',
  CASH_OUT: 'cash-out',
  CASH_IN: 'cash-in',
  TRANSFER: 'transfer',
  DEBIT: 'debit',
  PAYMENT: 'payment',
};

/** PHRASES rewrite the raw phrasings CEAP's text writers still produce, before the words pass below. */
const PHRASES: [RegExp, string][] = [
  [/\btip_amount >= 0\.2 \* fare_amount\b/g, 'a tip of at least 20% of the fare'],
  [/\bpayment_type = 1\b/g, 'the rider paid by card'],
  [/\bpayment_type = 2\b/g, 'the rider paid cash'],
  [/\b[Uu]se chip (Swipe|Chip|Online) Transaction(s?)\b/g, '$1 payments'],
  [/\b(Swipe|Chip|Online) payments holds\b/g, '$1 payments hold'],
  [/\bExtra is above 0\b/g, 'The extra surcharge is above 0'],
  [/\b[Tt]emplate id (t\d+)\b/g, 'log template $1'],
  [/(?<!log )\btemplate id\b/g, 'log template'],
  [/\b[Pp]u location\b/g, 'pickup zone'],
  [/\b[Dd]o location\b/g, 'drop-off zone'],
  [/\b[Nn]ame orig\b/g, 'sender account'],
  [/\b[Nn]ame dest\b/g, 'receiver account'],
  [/\b[Oo]ldbalance org\b/g, 'sender balance before'],
  [/\b[Nn]ewbalance orig\b/g, 'sender balance after'],
  [/\b[Oo]ldbalance dest\b/g, 'receiver balance before'],
  [/\b[Nn]ewbalance dest\b/g, 'receiver balance after'],
  [/\bwhere kind = /g, 'where the type is '],
  [/\b([a-z]+) in [a-z]+_\1\b/g, '$1'],
  [/\bphotos qty\b/g, 'photo count'],
  [/\bminus ([\d,.]+) to ([\d,.]+)\b/g, 'minus $2 to minus $1'],
  [/\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\.([a-z][a-z0-9]*(?:_[a-z0-9]+)*)\b/g, '$1'],
  [/\b[Ll]earned on (\w+?)s? in milestone \w+/g, 'CEAP does not learn this on $1s yet'],
  [/\b[Pp]lanned for milestone \w+/g, 'Not built yet'],
  [/,? (?:in|from|since|after|until) milestone \w+/gi, ' later'],
  [/\(?milestones? \d\w*\)?/gi, 'a later step'],
  [/\b([A-Z][a-z]{2} \d{4}) to \1\b/g, 'in $1'],
  [/\b(\w+ (\d{4})) \2 version\b/g, '$1 version'],
  [/\bwhere hour >= (\d+)/g, 'from $1:00 on'],
  [/\bwhere hour < (\d+)/g, 'before $1:00'],
  [/(?<!template )\b(t\d+) (?=\d[\d.]*% \()/g, 'template $1 '],
  [/\bNoaa\b/g, 'NOAA'],
  [/\bFhv\b/g, 'FHV'],
  [/\bIbm\b/g, 'IBM'],
  [/\bHdfs\b/g, 'HDFS'],
  [/\bTlc\b/g, 'TLC'],
  [/\bNyc\b/g, 'NYC'],
  [/\bPaysim\b/g, 'PaySim'],
];

function escape(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

const VALUES = new RegExp(`\\b(${Object.keys(VALUE_WORDS).sort((a, b) => b.length - a.length).map(escape).join('|')})\\b`, 'g');

/** plainWords rewrites owner text in words: raw rule phrasings, column names and known code values become their plain names. */
export function plainWords(text: string): string {
  let out = text;
  for (const [pattern, words] of PHRASES) out = out.replace(pattern, words);
  out = out.replace(/\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b/g, (name) => COLUMN_WORDS[name] ?? name.replace(/_id$/, '').replace(/_/g, ' '));
  out = out.replace(/\b(pulocationid|dolocationid|ratecodeid)\b/gi, (name) => COLUMN_WORDS[name.toLowerCase()]);
  return out.replace(VALUES, (code) => VALUE_WORDS[code]).replace(/\b([\w-]+(?: [\w-]+)*) \(\1\)/g, '$1');
}

const RULE_WORDS: [RegExp, string][] = [
  [/\bregexp_like\(\s*(\w+)\s*,\s*('[^']*')\s*\)/gi, '$1 has the pattern $2'],
  [/\bLIKE '([^'%_]*)%'/gi, "starts with '$1'"],
  [/\bIS NOT NULL\b/gi, 'has a value'],
  [/\bIS NULL\b/gi, 'has no value'],
  [/<>\s*''|!=\s*''/g, 'is not blank'],
  [/=\s*''/g, 'is blank'],
  [/\bNOT\b/g, 'not'],
  [/\bAND\b/g, 'and'],
  [/\bOR\b/g, 'or'],
  [/\bBETWEEN\b/g, 'between'],
  [/\bIN\b/g, 'is one of'],
  [/>=/g, 'is at least'],
  [/<=/g, 'is at most'],
  [/<>|!=/g, 'is not'],
  [/>/g, 'is above'],
  [/</g, 'is below'],
  [/=/g, 'is'],
];

export function ruleWords(rule: string): string {
  let out = rule.trim();
  for (const [pattern, words] of RULE_WORDS) out = out.replace(pattern, words);
  out = plainWords(out.replace(/\s+/g, ' '));
  return out.charAt(0).toUpperCase() + out.slice(1) + (out.endsWith('.') ? '' : '.');
}

/** columnName is a column's plain name for a heading: its known words, else its name as words; '' stays ''. */
export function columnName(name: string): string {
  const words = COLUMN_WORDS[name.toLowerCase()];
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : '';
}

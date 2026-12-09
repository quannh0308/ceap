export function grade(score: number, bonus: number, late: boolean, retry: boolean): string {
  if (score > 90) return 'a';
  if (score > 80) return 'b';
  if (score > 70) return 'c';
  if (bonus > 5 && !late) return 'c';
  if (retry || bonus > 2) return 'd';
  if (late && retry) return 'e';
  return 'f';
}

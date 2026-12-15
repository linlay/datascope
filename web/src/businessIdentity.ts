export type BusinessIdentity = number | string;

export function trialIdentity(input: string | null, fallback: BusinessIdentity, username = false): BusinessIdentity {
  if (!input) return fallback;
  if (username || input === fallback) return input;
  const number = Number(input);
  return /^[1-9]\d*$/.test(input) && Number.isSafeInteger(number) ? number : input;
}

export function identityArgument(identity: BusinessIdentity) {
  return typeof identity === 'string' ? { business_username: identity } : { business_user_id: identity };
}

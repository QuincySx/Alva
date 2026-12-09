"""A per-trial admission check, run between serialized model requests."""


class TokenBudget:
    def __init__(self, limit):
        if type(limit) is not int or limit < 1:
            raise ValueError("token limit must be a positive integer")
        self.limit = limit
        self.spent = 0
        self.reason = None
        self.blocked = False

    def settle(self, call):
        usage = call.get('usage') or {}
        parts = [usage.get(k) for k in ('prompt_tokens', 'completion_tokens')]
        if all(type(n) is int and n >= 0 for n in parts):
            self.spent += sum(parts)
            if self.spent >= self.limit:
                self.reason = 'token_limit'
        elif call.get('status') in (None, 200):
            self.reason = 'usage_unknown'

    def admit(self):
        if self.reason:
            if not self.blocked:
                print(f"Stopping benchmark trial: {self.reason}, "
                      f"{self.spent:,} known tokens (limit {self.limit:,})", flush=True)
            self.blocked = True
            return False
        return True

    def evidence(self):
        return dict(reason=self.reason, known_tokens=self.spent, limit=self.limit)

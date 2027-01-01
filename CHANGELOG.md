# Changes

One line for each published version, the newest first.

- 0.2.0: The SDK covers utmvc and reese84 beside sensor. Each has one call that gets a payload, and a visit that ends with the new step `set_cookie`. A reese84 call may take 60 seconds unless you set a time limit, and the SDK renews no cookie by itself. In Python, a call that gives up no longer breaks the calls beside it. A caller written for 0.1.0 or 0.1.1 runs unchanged.
- 0.1.1: A sensor visit has `is_done`, which says whether it needs no more payloads and asks Tamago for nothing. The examples use it, so a caller that stops at its own limit pays for no payload more. The pages say that sensor needs `ip`.
- 0.1.0: The first version. It covers sensor in Rust, Go, Python, and TypeScript and JavaScript.

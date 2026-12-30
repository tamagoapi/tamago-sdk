import { Busy, Failure, Tamago } from "tamagoapi";

const tamago = new Tamago(process.env.TAMAGO_API_KEY ?? "");

try {
  const { payload } = await tamago.sensor({
    pageUrl: "https://www.example.com/",
    userAgent:
      "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/155.0.0.0 Safari/537.36",
    ip: "203.0.113.7",
    abck: "the _abck cookie the site set",
    bmSz: "the bm_sz cookie the site set",
    scriptUrl: "https://www.example.com/made-up/script.js",
    script: "the whole script, as the site served it",
  });
  console.log(payload);
} catch (failure) {
  if (failure instanceof Busy) console.error("Tamago is busy. Try again later.");
  else if (failure instanceof Failure) console.error(failure.code, failure.message);
  else throw failure;
  process.exitCode = 1;
}

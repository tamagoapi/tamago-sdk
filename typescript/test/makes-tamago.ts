import { setTimeout as wait } from "node:timers/promises";
import { Failure, Tamago } from "tamagoapi";
import { made } from "./stand-in.ts";

const [address = "", call, timeLimit = "30"] = process.argv.slice(2);
const tamago = new Tamago("made-up API key", { address, timeLimit: Number(timeLimit) });
const visit = { ...made, protection: "sensor", page: "" } as const;
try {
  if (call === "waits") await wait(500);
  if (call === "usage") console.log((await tamago.usage()).remaining);
  if (call === "visit") await tamago.startVisit(visit);
} catch (failure) {
  if (!(failure instanceof Failure)) throw failure;
  console.log(failure.name);
}

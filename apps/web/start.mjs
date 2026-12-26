// Starts the website in as many processes as DMS_WEB_PROCESSES says. Node.js draws pages on one
// processor core only, and that is what limits how many people can click at once (docs/LOAD.md).
// They share nothing: every page asks the API.
import cluster from "node:cluster";

const number = Number(process.env.DMS_WEB_PROCESSES ?? 1);
if (!Number.isInteger(number) || number < 1 || number > 64) {
  console.error("DMS_WEB_PROCESSES must be a number from 1 to 64.");
  process.exit(1);
}

if (number === 1 || cluster.isWorker) {
  await import("./server.js");
} else {
  let stopping = false;
  const start = () => {
    const begun = Date.now();
    cluster.fork().on("exit", (code, signal) => {
      if (stopping) return;
      console.error(`A process of the website has ended (${signal ?? code}).`);
      // One that cannot even start will not get better here. Then the container starts again.
      if (Date.now() - begun < 10_000) process.exit(1);
      start();
    });
  };
  for (const signal of ["SIGTERM", "SIGINT"]) {
    process.on(signal, () => {
      stopping = true;
      for (const worker of Object.values(cluster.workers)) worker.process.kill(signal);
    });
  }
  for (let i = 0; i < number; i++) start();
}

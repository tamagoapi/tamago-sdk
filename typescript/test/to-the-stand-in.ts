import tls from "node:tls";

const { SITE_PORT, STAND_IN_PORT } = process.env;
const connect = tls.connect as (options: tls.ConnectionOptions) => tls.TLSSocket;
const toTheStandIn = (options: tls.ConnectionOptions) => {
  const port = options.host === "www.example.com" ? SITE_PORT : STAND_IN_PORT;
  return connect({ ...options, host: "127.0.0.1", port: Number(port) });
};
tls.connect = toTheStandIn as typeof tls.connect;

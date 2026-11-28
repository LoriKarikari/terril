const http = require("http");
const { model } = require("./generated/client.json");
http.createServer((_, res) => res.end(`client generated for ${model}`)).listen(process.env.PORT);

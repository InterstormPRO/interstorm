// Minimal MCP stdio server used to measure a chat turn WITHOUT the real
// Paca MCP server. Same wire shape the runner's hand-rolled client speaks:
// one JSON-RPC object per line, an empty tool list, nothing else.
const readline = require("node:readline");

const rl = readline.createInterface({ input: process.stdin });

rl.on("line", (line) => {
	let msg;
	try {
		msg = JSON.parse(line);
	} catch {
		return;
	}
	if (msg.id === undefined || msg.id === null) return;
	let result = {};
	if (msg.method === "initialize") {
		result = {
			protocolVersion: "2024-11-05",
			capabilities: { tools: {} },
			serverInfo: { name: "stub", version: "0.0.0" },
		};
	} else if (msg.method === "tools/list") {
		result = { tools: [] };
	}
	process.stdout.write(
		`${JSON.stringify({ jsonrpc: "2.0", id: msg.id, result })}\n`,
	);
});

import OpenAI from "openai";

const inject = process.argv.includes("--inject");
const client = inject
  ? // Inject mode: cupboard run sets OPENAI_API_KEY in the environment.
    new OpenAI()
  : // Proxy mode: cupboard serve adds the real key on 127.0.0.1:9090.
    new OpenAI({ baseURL: "http://127.0.0.1:9090/openai/v1", apiKey: "unused" });

const reply = await client.chat.completions.create({
  model: "gpt-4o-mini",
  messages: [{ role: "user", content: "Say hello in five words." }],
});
console.log(reply.choices[0].message.content);

const stream = await client.chat.completions.create({
  model: "gpt-4o-mini",
  messages: [{ role: "user", content: "Count from 1 to 5." }],
  stream: true,
});
for await (const chunk of stream) {
  process.stdout.write(chunk.choices[0]?.delta?.content ?? "");
}
console.log();

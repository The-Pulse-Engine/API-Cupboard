import sys
from openai import OpenAI

if "--inject" in sys.argv:
    # Inject mode: cupboard run sets OPENAI_API_KEY in the environment.
    client = OpenAI()
else:
    # Proxy mode: cupboard serve adds the real key on 127.0.0.1:9090.
    client = OpenAI(base_url="http://127.0.0.1:9090/openai/v1", api_key="unused")

reply = client.chat.completions.create(
    model="gpt-4o-mini",
    messages=[{"role": "user", "content": "Say hello in five words."}],
)
print(reply.choices[0].message.content)

stream = client.chat.completions.create(
    model="gpt-4o-mini",
    messages=[{"role": "user", "content": "Count from 1 to 5."}],
    stream=True,
)
for chunk in stream:
    if chunk.choices:
        print(chunk.choices[0].delta.content or "", end="", flush=True)
print()

# Python example

Calls the OpenAI chat completions API (normal and streaming) using API Cupboard in both proxy mode and inject mode.

## Setup

Install the SDK:

```sh
pip install -r requirements.txt
```

Save your OpenAI key once in the `openai` shelf (`https://api.openai.com`):

```sh
cupboard add openai
```

## Proxy mode

Start the proxy in one terminal:

```sh
cupboard serve
```

Run the script in another terminal from this directory:

```sh
python app.py
```

The script sends `api_key="unused"` to `http://127.0.0.1:9090/openai/v1`, and `cupboard serve` attaches the real key.

## Inject mode

Run the script through `cupboard run` from this directory (uses `cupboard.toml`):

```sh
cupboard run -- python app.py --inject
```

`cupboard run` reads `cupboard.toml` and sets `OPENAI_API_KEY` in the process environment.

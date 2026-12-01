from managed_deepagents import define_deep_agent

from middleware.deepmode_guard import DeepmodeGuard

agent = define_deep_agent(
    name="deepmode-worker",
    model="openai:gpt-6.1-sol",
    middleware=[DeepmodeGuard()],
)

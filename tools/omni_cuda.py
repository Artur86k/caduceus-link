"""Load a local OmniVoice model for Caduceus Link Desktop on Windows."""
import os
from pathlib import Path

os.environ.update(HF_HUB_OFFLINE="1", HF_HUB_DISABLE_PROGRESS_BARS="1", TOKENIZERS_PARALLELISM="false")

import torch
from omnivoice import OmniVoice


class HostEmbedding(torch.nn.Module):
    """Leave the full text vocabulary on CPU and transfer only the selected rows."""

    def __init__(self, layer):
        super().__init__()
        # Avoid registering the embedding as a submodule moved by model.to().
        self.lookup = [layer]

    def forward(self, ids):
        return self.lookup[0](ids.cpu()).to(ids.device)


def load():
    torch.set_num_threads(6)
    if not torch.cuda.is_available() or torch.cuda.mem_get_info()[0] < 1300 * 2**20:
        raise RuntimeError("Insufficient free CUDA memory for OmniVoice")
    folder = Path(__file__).resolve().parent / "omni-model"
    model = OmniVoice.from_pretrained(str(folder), device_map="cpu", dtype=torch.float32)
    codec = model.audio_tokenizer
    model.audio_tokenizer = None
    model.to(dtype=torch.bfloat16)
    model.llm.embed_tokens = HostEmbedding(model.llm.embed_tokens)
    model.to("cuda")
    model.audio_tokenizer = codec
    return model.eval()

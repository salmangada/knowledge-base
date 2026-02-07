from abc import ABC, abstractmethod


class BaseParser(ABC):
    """Base class for document parsers."""

    @abstractmethod
    def parse(self, file_content: bytes, file_name: str) -> str:
        """Parse file content and return extracted text.

        Args:
            file_content: Raw bytes of the file
            file_name: Original filename

        Returns:
            Extracted text as a string
        """
        pass

# Keywords

Some text that should not be interpreted as a keyword.
And a part of a regex that should also not be interpreted as a keyword:

(delicious).*(pie|recipes

## Food

```regex
(?i)\b(Apple|peach)
(?i)banana Split
(?i)(delicious).*(pie|recipes)
(?i)ice \w* cream
(?i)(cold)[^.!?]*(pizza)
```

## Should not match

```regex
(?i)mis\w*pi
```

## Etc

```regex
\bas\b
All\Wof\Wus
```

## Positive lookahead 🤘

```regex
(?i)^(?=.*(king|queen))(?=.*long).*
```

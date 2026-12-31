<?php

declare(strict_types=1);

namespace Platformsh\Cli\Command\Metrics;

use Platformsh\Cli\Model\Metrics\Aggregation;
use Platformsh\Cli\Model\Metrics\Field;
use Platformsh\Cli\Model\Metrics\Format;
use Platformsh\Cli\Model\Metrics\MetricKind;
use Platformsh\Cli\Model\Metrics\SourceField;
use Platformsh\Cli\Model\Metrics\SourceFieldPercentage;
use Platformsh\Cli\Selector\Selector;
use Platformsh\Cli\Selector\SelectorConfig;
use Platformsh\Cli\Service\Io;
use Platformsh\Cli\Service\Observability;
use Platformsh\Cli\Service\PropertyFormatter;
use Platformsh\Cli\Service\ResourcesUtil;
use Platformsh\Cli\Service\Config;
use Platformsh\Cli\Service\Api;
use Platformsh\Cli\Service\Table;
use Symfony\Contracts\Service\Attribute\Required;
use GuzzleHttp\Exception\BadResponseException;
use GuzzleHttp\Psr7\Request;
use Khill\Duration\Duration;
use Platformsh\Cli\Command\CommandBase;
use Platformsh\Cli\Console\AdaptiveTableCell;
use Platformsh\Cli\Console\ArrayArgument;
use Platformsh\Cli\Console\Option;
use Platformsh\Cli\Model\Metrics\Query;
use Platformsh\Cli\Model\Metrics\TimeSpec;
use Platformsh\Cli\Util\Wildcard;
use Platformsh\Client\Exception\ApiResponseException;
use Platformsh\Client\Model\Deployment\WebApp;
use Platformsh\Client\Model\Deployment\Worker;
use Platformsh\Client\Model\Environment;
use Symfony\Component\Console\Helper\TableSeparator;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Input\InputOption;
use Symfony\Component\Console\Output\OutputInterface;

abstract class MetricsCommandBase extends CommandBase
{
    private Io $io;
    private PropertyFormatter $propertyFormatter;
    private Config $config;
    private Api $api;
    private Observability $observability;
    private ResourcesUtil $resourcesUtil;

    public const MIN_INTERVAL = 60; // 1 minute

    public const MIN_RANGE = 300; // 5 minutes
    public const DEFAULT_RANGE = 600;

    // The mountpoint key of the network storage volume (used by "storage" mounts).
    private const NETWORK_STORAGE_MOUNTPOINT = 'storage';

    // Mountpoint keys added to each service's data, by container type (see mapDisks()).
    protected const STORAGE = '@storage';
    protected const INSTANCE_DISK = '@instance';

    // The mountpoint key of an app's object storage, whose inodes are the object count.
    protected const OBJECT_STORAGE = 'object storage';

    // Data points that started within this many seconds of now may still be missing services.
    private const LATEST_SETTLE_TIME = 120;

    /** Seconds per duration unit. */
    private const DURATION_UNITS = ['d' => 86400, 'h' => 3600, 'm' => 60, 's' => 1];

    /**
     * @var bool whether services have been identified that use high memory
     */
    private bool $foundHighMemoryServices = false;

    public function __construct(
        protected readonly Selector $selector,
        protected readonly Table $table,
    ) {
        parent::__construct();
    }

    #[Required]
    public function autowire(Api $api, Config $config, Io $io, Observability $observability, PropertyFormatter $propertyFormatter, ResourcesUtil $resourcesUtil): void
    {
        $this->resourcesUtil = $resourcesUtil;
        $this->observability = $observability;
        $this->api = $api;
        $this->config = $config;
        $this->propertyFormatter = $propertyFormatter;
        $this->io = $io;
    }

    public function isEnabled(): bool
    {
        if (!$this->config->getBool('api.metrics')) {
            return false;
        }

        return parent::isEnabled();
    }

    protected function addMetricsOptions(): self
    {
        $duration = new Duration();
        $this->addOption(
            'range',
            'r',
            InputOption::VALUE_REQUIRED,
            'The time range. Metrics will be loaded for this duration until the end time (--to).'
            . "\n" . 'You can specify units: hours (h), minutes (m), or seconds (s).'
            . "\n" . \sprintf(
                'Minimum <comment>%s</comment>, maximum <comment>8h</comment> or more (depending on the project), default <comment>%s</comment>.',
                $duration->humanize(self::MIN_RANGE),
                $duration->humanize(self::DEFAULT_RANGE),
            ),
        );
        // The $default is left at null so the lack of input can be detected.
        $this->addOption(
            'interval',
            'i',
            InputOption::VALUE_REQUIRED,
            'The time interval. Defaults to a division of the range.'
            . "\n" . 'You can specify units: hours (h), minutes (m), or seconds (s).'
            . "\n" . \sprintf('Minimum <comment>%s</comment>.', $duration->humanize(self::MIN_INTERVAL)),
        );
        $this->addOption('to', null, InputOption::VALUE_REQUIRED, 'The end time. Defaults to now.');
        $this->addOption('latest', '1', InputOption::VALUE_NONE, 'Show only the latest single data point' . "\n" . 'Points that started in the last 2 minutes are skipped if they have fewer services than an older point.');
        $this->addOption('service', 's', InputOption::VALUE_REQUIRED | InputOption::VALUE_IS_ARRAY, 'Filter by service or application name' . "\n" . Wildcard::HELP);
        $this->addOption('type', null, InputOption::VALUE_REQUIRED | InputOption::VALUE_IS_ARRAY, 'Filter by service type (if --service is not provided). The version is not required.' . "\n" . Wildcard::HELP);

        return $this;
    }

    /**
     * @param InputInterface $input
     * @param array<String> $metricTypes
     * @param array<String> $metricAggs
     * @return array{array<mixed>, Environment}
     * @throws \GuzzleHttp\Exception\GuzzleException
     */
    protected function processQuery(InputInterface $input, array $metricTypes, array $metricAggs): array
    {
        // Common
        $timeSpec = $this->validateTimeInput($input);
        if (false === $timeSpec) {
            throw new \InvalidArgumentException('Invalid time input. Please check the --range, --to, and --interval options.');
        }

        // Common
        $selection = $this->selector->getSelection($input, new SelectorConfig(selectDefaultEnv: true, chooseEnvFilter: $this->getChooseEnvFilter()));
        $environment = $selection->getEnvironment();

        // Common
        if (!$this->table->formatIsMachineReadable()) {
            $this->selector->ensurePrintedSelection($selection);
        }

        if (!$link = Observability::getLink($this->observability->getEntrypoint($environment), 'resources_overview')) {
            throw new \InvalidArgumentException('Observability API link not found for the environment.');
        }

        $query = Query::fromTimeSpec($timeSpec);

        $metricsQueryUrl = $link;

        $selectedServiceNames = $this->getServices($input, $environment);
        if (!empty($selectedServiceNames)) {
            $this->io->debug('Selected service(s): ' . implode(', ', $selectedServiceNames));
            $query->setServices($selectedServiceNames);
        }
        $this->io->debug('Selected type(s): ' . implode(', ', $metricTypes));
        $query->setTypes($metricTypes);
        $this->io->debug('Selected agg(s): ' . implode(', ', $metricAggs));
        $query->setAggs($metricAggs);

        if ($this->stdErr->isDebug()) {
            $this->io->debug('Metrics query: ' . json_encode($query->asArray(), JSON_PRETTY_PRINT | JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES));
        }

        // Perform the metrics query.
        $client = $this->api->getHttpClient();
        $request = new Request('GET', $metricsQueryUrl . $query->asString());

        try {
            $result = $client->send($request);
        } catch (BadResponseException $e) {
            throw ApiResponseException::create($request, $e->getResponse(), $e);
        }

        // Decode the response.
        $content = $result->getBody()->__toString();
        $items = json_decode($content, true);

        if (empty($items) || !is_array($items)) {
            $this->stdErr->writeln('No data points found.');

            throw new \RuntimeException('No data points were found in the metrics response.');
        }

        // Filter to the latest complete data point if --latest is given.
        // Services' metrics can take a minute or two to arrive, so a point
        // that started recently is skipped if an older one has more services.
        if (Option::bool($input, 'latest')) {
            $settledBefore = time() - self::LATEST_SETTLE_TIME;
            $latest = null;
            foreach (array_reverse($items['data']) as $item) {
                if (empty($item['services'])) {
                    continue;
                }
                if ($latest === null || \count($item['services']) > \count($latest['services'])) {
                    $latest = $item;
                }
                if ((int) $item['timestamp'] <= $settledBefore) {
                    break;
                }
            }
            if ($latest !== null) {
                $items['data'] = [$latest];
            }
        }

        // It's possible that there is nothing to display, e.g. if the router
        // has been filtered out and no metrics were available for the other
        // services, perhaps because the environment was paused.
        if (empty($items['data'])) {
            $this->stdErr->writeln('No values were found to display.');

            if ('paused' === $environment->status) {
                $this->stdErr->writeln('');
                $this->stdErr->writeln('The environment is currently paused.');
                $this->stdErr->writeln('Metrics collection will start when the environment is redeployed.');
            }

            throw new \RuntimeException('No data points were found in the metrics response.');
        }

        return [$items, $environment];
    }

    /** @return list<string> */
    private function getServices(InputInterface $input, Environment $environment): array
    {
        // Select services based on the --service or --type options.
        $deployment = $this->api->getCurrentDeployment($environment);
        $allServices = array_merge($deployment->webapps, $deployment->services, $deployment->workers);
        $servicesInput = ArrayArgument::getOption($input, 'service');
        $selectedServiceNames = [];
        if (!empty($servicesInput)) {
            $selectedServiceNames = Wildcard::select(array_merge(array_keys($allServices), ['router']), $servicesInput);
            if (!$selectedServiceNames) {
                $this->stdErr->writeln('No services were found matching the name(s): <error>' . implode(', ', $servicesInput) . '</error>');

                throw new \RuntimeException('No services were found matching the name(s): ' . implode(', ', $servicesInput));
            }
        } elseif ($typeInput = ArrayArgument::getOption($input, 'type')) {
            $byType = ['router' => ['router']];
            foreach ($allServices as $name => $service) {
                $type = $service->type;
                [$prefix] = explode(':', $service->type, 2);
                $byType[$type][] = $name;
                $byType[$prefix][] = $name;
            }
            $selectedKeys = Wildcard::select(array_keys($byType), $typeInput);
            if (!$selectedKeys) {
                $this->stdErr->writeln('No services were found matching the type(s): <error>' . implode(', ', $typeInput) . '</error>');

                throw new \RuntimeException('No services were found matching the type(s): ' . implode(', ', $typeInput));
            }
            foreach ($selectedKeys as $selectedKey) {
                $selectedServiceNames = array_merge($selectedServiceNames, $byType[$selectedKey]);
            }
        }

        // Reindex the names, as the keys are used in the API query.
        return array_values(array_unique($selectedServiceNames));
    }

    /**
     * Returns fields for a disk's usage, keyed by $diskPrefix and $inodesPrefix.
     *
     * @return array<string, Field>
     */
    protected function diskFields(string $mountpoint, bool $bytes, string $diskPrefix, string $inodesPrefix): array
    {
        $used = new SourceField(MetricKind::DiskUsed, Aggregation::Avg, $mountpoint);
        $limit = new SourceField(MetricKind::DiskLimit, Aggregation::Max, $mountpoint);
        $iused = new SourceField(MetricKind::InodesUsed, Aggregation::Avg, $mountpoint);
        $ilimit = new SourceField(MetricKind::InodesLimit, Aggregation::Max, $mountpoint);

        return [
            $diskPrefix . 'used' => new Field($bytes ? Format::Rounded : Format::Disk, $used),
            $diskPrefix . 'limit' => new Field($bytes ? Format::Rounded : Format::Disk, $limit),
            $diskPrefix . 'percent' => new Field(Format::Percent, new SourceFieldPercentage($used, $limit)),
            $inodesPrefix . 'used' => new Field(Format::Rounded, $iused),
            $inodesPrefix . 'limit' => new Field(Format::Rounded, $ilimit),
            $inodesPrefix . 'percent' => new Field(Format::Percent, new SourceFieldPercentage($iused, $ilimit)),
        ];
    }

    /**
     * Adds the header and fields of the deprecated columns requested in --columns.
     *
     * @param array<string, string> $header
     * @param array<string, Field> $fields
     * @param array<string, string> $deprecatedHeader
     * @param array<string, Field> $deprecatedFields
     * @param array<string, string> $replacements
     *   A map of deprecated column names to a description of their replacements.
     * @return array{array<string, string>, array<string, Field>}
     */
    protected function addDeprecatedColumns(array $header, array $fields, array $deprecatedHeader, array $deprecatedFields, array $replacements, OutputInterface $output): array
    {
        foreach ($this->table->requestedDeprecatedColumns($replacements, $header, $output) as $column) {
            $header[$column] = $deprecatedHeader[$column];
            $fields[$column] = $deprecatedFields[$column];
        }

        return [$header, $fields];
    }

    /**
     * Returns fields for an app's object storage, keyed by $prefix.
     *
     * @return array<string, Field>
     */
    protected function objectStorageFields(bool $bytes, string $prefix): array
    {
        $used = new SourceField(MetricKind::DiskUsed, Aggregation::Avg, self::OBJECT_STORAGE);
        $limit = new SourceField(MetricKind::DiskLimit, Aggregation::Max, self::OBJECT_STORAGE);

        return [
            $prefix . 'used' => new Field($bytes ? Format::Rounded : Format::Disk, $used),
            $prefix . 'limit' => new Field($bytes ? Format::Rounded : Format::Disk, $limit),
            $prefix . 'percent' => new Field(Format::Percent, new SourceFieldPercentage($used, $limit)),
            $prefix . 'count' => new Field(Format::Rounded, new SourceField(MetricKind::InodesUsed, Aggregation::Avg, self::OBJECT_STORAGE)),
        ];
    }

    /**
     * Checks whether instance disk columns should be shown by default.
     *
     * They are shown in machine-readable formats (for stable output), or in
     * tables if a returned app or worker has instance mounts.
     *
     * @param array<mixed> $values
     */
    protected function showInstanceDisk(array $values, Environment $environment): bool
    {
        if ($this->table->formatIsMachineReadable()) {
            return true;
        }
        foreach ($this->returnedApps($this->reportedMountpoints($values), $environment) as $app) {
            if (ResourcesUtil::hasInstanceMounts($app)) {
                return true;
            }
        }

        return false;
    }

    /**
     * Checks whether object storage columns should be shown by default.
     *
     * They are shown in machine-readable formats (for stable output), or in
     * tables if a returned service reports object storage, or a returned app
     * has an object storage quota.
     *
     * @param array<mixed> $values
     */
    protected function showObjectStorage(array $values, Environment $environment): bool
    {
        if ($this->table->formatIsMachineReadable()) {
            return true;
        }
        $mountpoints = $this->reportedMountpoints($values);
        foreach ($mountpoints as $serviceMountpoints) {
            if (isset($serviceMountpoints[self::OBJECT_STORAGE])) {
                return true;
            }
        }
        foreach ($this->returnedApps($mountpoints, $environment) as $app) {
            if ($app instanceof WebApp && ($this->resourcesUtil->resources($app)['object_storage'] ?? 0) > 0) {
                return true;
            }
        }

        return false;
    }

    /**
     * Returns the mountpoints reported by each service in the metrics data, keyed by service name.
     *
     * @param array<mixed> $values
     * @return array<array<mixed>>
     */
    private function reportedMountpoints(array $values): array
    {
        $result = [];
        $data = $values['data'] ?? [];
        foreach (\is_array($data) ? $data : [] as $point) {
            $services = \is_array($point) ? $point['services'] ?? [] : [];
            foreach (\is_array($services) ? $services : [] as $name => $service) {
                $mountpoints = \is_array($service) ? $service['mountpoints'] ?? [] : [];
                $result[$name] = ($result[$name] ?? []) + (\is_array($mountpoints) ? $mountpoints : []);
            }
        }

        return $result;
    }

    /**
     * Returns the deployment's apps and workers that are in the metrics data.
     *
     * @param array<array<mixed>> $mountpoints
     * @return array<WebApp|Worker>
     */
    private function returnedApps(array $mountpoints, Environment $environment): array
    {
        $deployment = $this->api->getCurrentDeployment($environment);

        return array_intersect_key(array_merge($deployment->webapps, $deployment->workers), $mountpoints);
    }

    protected function getChooseEnvFilter(): ?callable
    {
        return null;
    }


    /**
     * Validates the interval and range input, and finds defaults.
     *
     * Sets the startTime, endTime, and interval properties.
     *
     * @see self::startTime, self::$endTime, self::$interval
     */
    protected function validateTimeInput(InputInterface $input): false|TimeSpec
    {
        if (($to = Option::stringOrNull($input, 'to')) !== null) {
            $endTime = \strtotime($to);
            if ($endTime === false) {
                $this->stdErr->writeln('Failed to parse --to time: ' . $to);

                return false;
            }
        } else {
            $endTime = time();
        }
        if (($rangeStr = Option::stringOrNull($input, 'range')) !== null) {
            $rangeSeconds = $this->parseDuration($rangeStr);
            if (!$rangeSeconds) {
                $this->stdErr->writeln('Invalid --range: <error>' . $rangeStr . '</error>');

                return false;
            } elseif ($rangeSeconds < self::MIN_RANGE) {
                $this->stdErr->writeln(\sprintf('The --range <error>%s</error> is too short: it must be at least %d seconds (%s).', $rangeStr, self::MIN_RANGE, (new Duration())->humanize(self::MIN_RANGE)));

                return false;
            }
        } else {
            $rangeSeconds = self::DEFAULT_RANGE;
        }

        $startTime = $endTime - $rangeSeconds;
        $interval = null;

        if (($intervalString = Option::stringOrNull($input, 'interval')) !== null) {
            $interval = $this->parseDuration($intervalString);
            if (!$interval) {
                $this->stdErr->writeln('Invalid --interval: <error>' . $intervalString . '</error>');

                return false;
            } elseif ($interval < self::MIN_INTERVAL) {
                $this->stdErr->writeln(\sprintf('The --interval <error>%s</error> is too short: it must be at least %d seconds (%s).', $intervalString, self::MIN_INTERVAL, (new Duration())->humanize(self::MIN_INTERVAL)));

                return false;
            }

            if ($interval > $endTime - $startTime) {
                $this->stdErr->writeln(\sprintf('The --interval <error>%s</error> is invalid. It cannot be greater than the selected time range', $intervalString));

                return false;
            }
        }

        return new TimeSpec($startTime, $endTime, $interval);
    }

    /**
     * Parses a duration in seconds, with day, hour, minute and second units (e.g. "1h30m"), or in colon notation
     * (e.g. "1:30:00"), to a number of seconds.
     *
     * Returns null if the duration is invalid.
     */
    private function parseDuration(string $value): ?int
    {
        $value = \trim($value);
        if (\ctype_digit($value)) {
            return (int) $value;
        }
        // Colon notation is [hours:]minutes:seconds, as in Khill\Duration.
        if (\preg_match('/^(?:(?<h>\d+):)?(?<m>\d+):(?<s>\d+(?:\.\d+)?)$/D', $value, $matches)) {
            return (int) \round((int) $matches['h'] * 3600 + (int) $matches['m'] * 60 + (float) $matches['s']);
        }
        // Units in order, each with an optional space before it, e.g. "1d 2h", "1.5h" or "30 m".
        $pattern = '/^
            (?:(?<d>\d+(?:\.\d+)?)\s?d)? \s*
            (?:(?<h>\d+(?:\.\d+)?)\s?h)? \s*
            (?:(?<m>\d+(?:\.\d+)?)\s?m)? \s*
            (?:(?<s>\d+(?:\.\d+)?)\s?s)?
        $/ixD';
        if ($value === '' || !\preg_match($pattern, $value, $matches)) {
            return null;
        }
        $seconds = 0.0;
        foreach (self::DURATION_UNITS as $unit => $factor) {
            $seconds += (float) ($matches[$unit] ?? 0) * $factor;
        }

        return (int) \round($seconds);
    }

    /**
     * @param array<mixed> $values
     * @param array<mixed> $fieldMapping
     * @param Environment $environment
     * @return array<mixed>
     * @throws \Exception
     */
    protected function buildRows(array $values, array $fieldMapping, Environment $environment): array
    {
        $sortServices = $this->getSortedServices($environment);
        $machineReadable = $this->table->formatIsMachineReadable();
        $serviceTypes = [];

        $rows = [];
        $lastCountPerTimestamp = 0;
        foreach ($values['data'] as $point) {
            $timestamp = $point['timestamp'];

            if (!isset($point['services']) || !is_array($point['services'])) {
                continue;
            }

            $byService = $point['services'];
            // Add a separator if there was more than one row for the previous timestamp.
            if ($lastCountPerTimestamp > 1) {
                $rows[] = new TableSeparator();
            }
            $startCount = count($rows);
            $formattedTimestamp = $this->propertyFormatter->formatDate($timestamp);

            uksort($byService, $sortServices);
            foreach ($byService as $service => $byDimension) {
                if (!isset($serviceTypes[$service])) {
                    $serviceTypes[$service] = $this->getServiceType($environment, $service);
                }
                if (is_array($byDimension) && is_string($service)) {
                    $byDimension = $this->mapDisks($byDimension, $this->isService($environment, $service));
                }

                $row = [];
                $row['timestamp'] = new AdaptiveTableCell($formattedTimestamp, ['wrap' => false]);
                $row['service'] = $service;
                $row['type'] = $this->propertyFormatter->format($serviceTypes[$service], 'service_type');
                foreach ($fieldMapping as $field => $fieldDefinition) {
                    /* @var Field $fieldDefinition */
                    $row[$field] = $fieldDefinition->format->format($this->getValueFromSource($byDimension, $fieldDefinition->value), $fieldDefinition->warn && !$machineReadable);
                }
                $rows[] = $row;
            }
            $lastCountPerTimestamp = count($rows) - $startCount;
        }

        return $rows;
    }

    /**
     * Adds the storage and instance disk to a service's data point, by container type.
     *
     * A service's storage is its /mnt volume. An app or worker has network
     * storage, and its /mnt is its instance disk. Others (e.g. the router)
     * have neither.
     *
     * @param array<mixed> $point
     * @return array<mixed>
     */
    private function mapDisks(array $point, ?bool $isService): array
    {
        if (!is_array($point['mountpoints'] ?? null)) {
            return $point;
        }
        $sources = match ($isService) {
            true => [self::STORAGE => '/mnt'],
            false => [self::STORAGE => self::NETWORK_STORAGE_MOUNTPOINT, self::INSTANCE_DISK => '/mnt'],
            null => [],
        };
        foreach ($sources as $key => $source) {
            if (isset($point['mountpoints'][$source])) {
                $point['mountpoints'][$key] = $point['mountpoints'][$source];
            }
        }

        return $point;
    }

    /**
     * Checks whether a container is a service (true), or an app or worker (false), or neither (null).
     */
    private function isService(Environment $environment, string $name): ?bool
    {
        $deployment = $this->api->getCurrentDeployment($environment);
        if (isset($deployment->services[$name])) {
            return true;
        }
        if (isset($deployment->webapps[$name]) || isset($deployment->workers[$name])) {
            return false;
        }

        return null;
    }

    private function getServiceType(Environment $environment, string $service): string
    {
        $deployment = $this->api->getCurrentDeployment($environment);

        if (isset($deployment->services[$service])) {
            $type = $deployment->services[$service]->type;
        } elseif (isset($deployment->webapps[$service])) {
            $type = $deployment->webapps[$service]->type;
        } elseif (isset($deployment->workers[$service])) {
            $type = $deployment->workers[$service]->type;
        } else {
            $type = '';
        }

        return $type;
    }

    private function getSortedServices(Environment $environment): \Closure
    {
        $deployment = $this->api->getCurrentDeployment($environment);

        // Create a closure which can sort services by name, putting apps and
        // workers first.
        $appAndWorkerNames = array_keys(array_merge($deployment->webapps, $deployment->workers));
        sort($appAndWorkerNames, SORT_NATURAL);
        $serviceNames = array_keys($deployment->services);
        sort($serviceNames, SORT_NATURAL);
        $nameOrder = array_flip(array_merge($appAndWorkerNames, $serviceNames, ['router']));
        $sortServices = function ($a, $b) use ($nameOrder): int {
            $aPos = $nameOrder[$a] ?? 1000;
            $bPos = $nameOrder[$b] ?? 1000;

            return $aPos > $bPos ? 1 : ($aPos < $bPos ? -1 : 0);
        };

        return $sortServices;
    }

    /**
     * @param array<mixed> $point
     * @param SourceField|SourceFieldPercentage $fieldDefinition
     * @return float|null
     */
    private function getValueFromSource(array $point, SourceField|SourceFieldPercentage $fieldDefinition): ?float
    {
        if ($fieldDefinition instanceof SourceFieldPercentage) {
            $value = $this->extractValue($point, $fieldDefinition->value);
            $limit = $this->extractValue($point, $fieldDefinition->limit);

            return $value !== null && $limit > 0 ? $value / $limit * 100 : null;
        }

        return $this->extractValue($point, $fieldDefinition);
    }

    /**
     * @param array<mixed> $point
     * @param SourceField $sourceField
     * @return float|null
     */
    private function extractValue(array $point, SourceField $sourceField): ?float
    {
        if (isset($sourceField->mountpoint)) {
            if (!isset($point['mountpoints'][$sourceField->mountpoint])) {
                return null;
            }
            // Storage, instance disks and object storage may not report every metric.
            if (\in_array($sourceField->mountpoint, [self::STORAGE, self::INSTANCE_DISK, self::OBJECT_STORAGE], true)) {
                return $point['mountpoints'][$sourceField->mountpoint][$sourceField->source->value][$sourceField->aggregation->value] ?? null;
            }
            if (!isset($point['mountpoints'][$sourceField->mountpoint][$sourceField->source->value])) {
                throw new \RuntimeException(\sprintf('Source "%s" not found in the mountpoint "%s".', $sourceField->source->value, $sourceField->mountpoint));
            }
            if (!isset($point['mountpoints'][$sourceField->mountpoint][$sourceField->source->value][$sourceField->aggregation->value])) {
                throw new \RuntimeException(\sprintf('Aggregation "%s" not found for source "%s" in mountpoint "%s".', $sourceField->aggregation->value, $sourceField->source->value, $sourceField->mountpoint));
            }

            return $point['mountpoints'][$sourceField->mountpoint][$sourceField->source->value][$sourceField->aggregation->value];
        }

        if (!isset($point[$sourceField->source->value])) {
            throw new \RuntimeException(\sprintf('Source "%s" not found in the data point.', $sourceField->source->value));
        }

        return $point[$sourceField->source->value][$sourceField->aggregation->value] ?? null;
    }

    /**
     * Shows an explanation if services were found that use high memory.
     */
    protected function explainHighMemoryServices(): void
    {
        if ($this->foundHighMemoryServices) {
            $this->stdErr->writeln('');
            $this->stdErr->writeln('<comment>Note:</comment> it is possible for service memory usage to appear high even in normal circumstances.');
        }
    }
}
